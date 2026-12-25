package ipsec

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"syscall"
	"time"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

const replayWindow = 2048 // packets that may overtake one another

// Pair keeps the packets of one GRE link encrypted.
type Pair struct {
	conn   *net.UDPConn
	kernel *xfrm
	x      *exchange
	failed chan error
	stop   sync.Once
	done   chan struct{} // closed when the goroutine has ended
}

// Open installs the policies, so that GRE packets of this link neither leave
// nor enter unencrypted, and starts the key exchange. It returns before the
// peer has answered.
func Open(cfg Config) (*Pair, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	conn, err := listen(cfg)
	if err != nil {
		return nil, err
	}
	k, err := newXFRM(cfg)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := k.open(); err != nil {
		k.nl.Close()
		_ = conn.Close()
		return nil, err
	}
	p := &Pair{conn: conn, kernel: k, failed: make(chan error, 1), done: make(chan struct{})}
	p.x = &exchange{cfg: cfg, kernel: k, write: func(b []byte) { _, _ = conn.Write(b) }}
	go p.run()
	return p, nil
}

// Failed delivers the error that ended the key exchange.
func (p *Pair) Failed() <-chan error { return p.failed }

// Close removes the keys and policies.
func (p *Pair) Close() error {
	p.stop.Do(func() { _ = p.conn.Close() })
	<-p.done
	p.x.close()
	return p.kernel.close()
}

func (p *Pair) run() {
	defer close(p.done)
	buf := make([]byte, 2048)
	due := time.Now()
	for {
		now := time.Now()
		if !now.Before(due) {
			if err := p.x.advance(now); err != nil {
				p.failed <- err
				return
			}
			due = now.Add(tick)
		}
		if p.conn.SetReadDeadline(due) != nil {
			return
		}
		n, err := p.conn.Read(buf)
		switch {
		case errors.Is(err, net.ErrClosed):
			return
		case err != nil: // the deadline, or an ICMP error about the peer
			if !errors.Is(err, unix.ECONNREFUSED) {
				continue
			}
			time.Sleep(10 * time.Millisecond)
		default:
			if err := p.x.receive(buf[:n], time.Now()); err != nil {
				p.failed <- err
				return
			}
		}
	}
}

func listen(cfg Config) (*net.UDPConn, error) {
	d := net.Dialer{LocalAddr: net.UDPAddrFromAddrPort(netip.AddrPortFrom(cfg.Local, uint16(cfg.Port)))}
	d.Control = func(_, _ string, rc syscall.RawConn) error {
		if !cfg.UDP {
			return nil
		}
		var serr error
		// The kernel takes the ESP packets off the socket and leaves the
		// messages that start with four zero bytes.
		err := rc.Control(func(fd uintptr) {
			serr = unix.SetsockoptInt(int(fd), unix.IPPROTO_UDP, unix.UDP_ENCAP, unix.UDP_ENCAP_ESPINUDP)
		})
		return errors.Join(err, serr)
	}
	c, err := d.DialContext(context.Background(), "udp", netip.AddrPortFrom(cfg.Peer, uint16(cfg.Port)).String())
	if err != nil {
		return nil, fmt.Errorf("ipsec key exchange: %w", err)
	}
	return c.(*net.UDPConn), nil
}

// xfrm is the kernel's side: one outgoing and one incoming policy, and two
// states for each session.
type xfrm struct {
	// nl keeps its socket, which stays in the network namespace of Open.
	nl      *netlink.Handle
	cfg     Config
	reqid   int
	out, in netlink.XfrmPolicy
}

func newXFRM(cfg Config) (*xfrm, error) {
	nl, err := netlink.NewHandle(unix.NETLINK_XFRM)
	if err != nil {
		return nil, fmt.Errorf("ipsec: %w", err)
	}
	h := sha256.New()
	h.Write(cfg.Local.AsSlice())
	h.Write(cfg.Peer.AsSlice())
	h.Write(binary.BigEndian.AppendUint32(nil, cfg.Key))
	k := &xfrm{nl: nl, cfg: cfg, reqid: int(binary.BigEndian.Uint32(h.Sum(nil))>>1 | 1)}
	policy := func(dir netlink.Dir, src, dst netip.Addr) netlink.XfrmPolicy {
		// Linux matches the halves of a GRE key as ports.
		return netlink.XfrmPolicy{
			Dir: dir, Src: host(src), Dst: host(dst), Proto: unix.IPPROTO_GRE, Priority: 1000,
			SrcPort: int(cfg.Key >> 16), DstPort: int(cfg.Key & 0xffff),
			Tmpls: []netlink.XfrmPolicyTmpl{{Src: src.AsSlice(), Dst: dst.AsSlice(), Proto: netlink.XFRM_PROTO_ESP, Mode: netlink.XFRM_MODE_TRANSPORT, Reqid: k.reqid}},
		}
	}
	k.out = policy(netlink.XFRM_DIR_OUT, cfg.Local, cfg.Peer)
	k.in = policy(netlink.XFRM_DIR_IN, cfg.Peer, cfg.Local)
	return k, nil
}

func host(a netip.Addr) *net.IPNet {
	return &net.IPNet{IP: a.AsSlice(), Mask: net.CIDRMask(a.BitLen(), a.BitLen())}
}

// open blocks outgoing packets until there are keys and requires ESP of
// incoming ones. What an earlier run left behind after a crash is replaced;
// the policy of another program is not.
func (k *xfrm) open() error {
	for _, p := range []netlink.XfrmPolicy{k.out, k.in} {
		found, err := k.nl.XfrmPolicyGet(&p)
		if err == nil && (len(found.Tmpls) > 1 || len(found.Tmpls) == 1 && found.Tmpls[0].Reqid != k.reqid) {
			return errors.New("ipsec: another program already protects these packets")
		}
	}
	states, err := k.nl.XfrmStateList(netlink.FAMILY_ALL)
	if err != nil {
		return fmt.Errorf("ipsec: %w", err)
	}
	for i := range states {
		if states[i].Reqid == k.reqid && states[i].Spi != 0 {
			_ = k.nl.XfrmStateDel(&states[i])
		}
	}
	blocked := k.out
	blocked.Action = netlink.XFRM_POLICY_BLOCK
	if err := k.nl.XfrmPolicyUpdate(&blocked); err != nil {
		return fmt.Errorf("ipsec: %w", err)
	}
	if err := k.nl.XfrmPolicyUpdate(&k.in); err != nil {
		return errors.Join(fmt.Errorf("ipsec: %w", err), k.nl.XfrmPolicyDel(&k.out))
	}
	return nil
}

func (k *xfrm) close() error {
	defer k.nl.Close()
	return errors.Join(k.nl.XfrmPolicyDel(&k.out), k.nl.XfrmPolicyDel(&k.in))
}

func (k *xfrm) state(src, dst netip.Addr, spi uint32) *netlink.XfrmState {
	return &netlink.XfrmState{Src: src.AsSlice(), Dst: dst.AsSlice(), Proto: netlink.XFRM_PROTO_ESP, Mode: netlink.XFRM_MODE_TRANSPORT, Spi: int(spi), Reqid: k.reqid}
}

func (k *xfrm) add(s *session) error {
	defer func() { clear(s.inKey); clear(s.outKey); s.inKey, s.outKey = nil, nil }()
	for _, sa := range []struct {
		*netlink.XfrmState
		key []byte
	}{{k.state(k.cfg.Peer, k.cfg.Local, s.in), s.inKey}, {k.state(k.cfg.Local, k.cfg.Peer, s.out), s.outKey}} {
		sa.ESN, sa.ReplayWindow = true, replayWindow
		sa.Aead = &netlink.XfrmStateAlgo{Name: "rfc4106(gcm(aes))", Key: sa.key, ICVLen: 128}
		if k.cfg.UDP {
			sa.Encap = &netlink.XfrmStateEncap{Type: netlink.XFRM_ENCAP_ESPINUDP, SrcPort: k.cfg.Port, DstPort: k.cfg.Port, OriginalAddress: make(net.IP, k.cfg.Local.BitLen()/8)}
		}
		if err := k.nl.XfrmStateAdd(sa.XfrmState); err != nil {
			k.drop(s)
			return fmt.Errorf("ipsec: install keys: %w", err)
		}
	}
	return nil
}

func (k *xfrm) use(s *session) error {
	p := k.out
	p.Tmpls = []netlink.XfrmPolicyTmpl{p.Tmpls[0]}
	p.Tmpls[0].Spi = int(s.out)
	if err := k.nl.XfrmPolicyUpdate(&p); err != nil {
		return fmt.Errorf("ipsec: use new keys: %w", err)
	}
	return nil
}

func (k *xfrm) drop(s *session) {
	_ = k.nl.XfrmStateDel(k.state(k.cfg.Peer, k.cfg.Local, s.in))
	_ = k.nl.XfrmStateDel(k.state(k.cfg.Local, k.cfg.Peer, s.out))
}
