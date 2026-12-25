package rawip

import (
	"context"
	"errors"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/bpf"

	"marmot/internal/transport"
)

const pingSysctl = "/proc/sys/net/ipv4/icmp_echo_ignore_all"

// shapeFilter passes packets with our tag, and of one flow if id is nonzero.
// toServer is the direction of the packets this end receives.
func shapeFilter(s *shape, v6, toServer bool, tag, id uint16) []bpf.Instruction {
	prog := []bpf.Instruction{bpf.LoadConstant{Dst: bpf.RegX, Val: 0}}
	if !v6 {
		prog = []bpf.Instruction{bpf.LoadMemShift{Off: 0}} // X = IPv4 header length
	}
	want := func(at, size int, v uint16) {
		prog = append(prog, bpf.LoadIndirect{Off: uint32(at), Size: size},
			bpf.JumpIf{Cond: bpf.JumpEqual, Val: uint32(v), SkipTrue: 1}, bpf.RetConstant{Val: 0})
	}
	want(s.tagAt, 2, tag)
	if id != 0 {
		want(s.idAt, 2, id)
	}
	if s.echo {
		// The peer's kernel echoes our requests with their own tag. A host
		// that dials and listens on one port would take them for new ones.
		typ, reply := echoTypes(v6)
		if !toServer {
			typ = reply
		}
		want(0, 1, uint16(typ))
	}
	return append(prog, bpf.RetConstant{Val: maxPacket})
}

// shapedPeer sends to one peer.
type shapedPeer struct {
	mu   sync.Mutex
	out  *sender
	s    *shape
	h    header
	tag  uint16
	id   uint16
	used time.Time
}

func (p *shapedPeer) send(pkts [][]byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, body := range pkts {
		if p.h.toServer || !p.s.echo {
			p.h.seq++
		}
		if err := p.out.add(p.s.appendShaped(p.out.buffer(), p.tag, p.id, p.h, body)); err != nil {
			return err
		}
	}
	return p.out.flush()
}

// dialedShape is the client end.
type dialedShape struct {
	sock   *rawSocket
	p      *shapedPeer
	local  netip.Addr
	remote netip.AddrPort
}

func dialShaped(ctx context.Context, name string, s *shape, remote netip.AddrPort, src netip.Addr) (*dialedShape, error) {
	toServer, toClient := shapeTags(name, remote.Port())
	id := uint16(1 + rand.Uint32N(0xFFFF)) //nolint:gosec // an identifier, not a secret
	sock, err := openRaw(ctx, s.proto, src.Is6(), src, shapeFilter(s, src.Is6(), false, toClient, id))
	if err != nil {
		return nil, err
	}
	p := &shapedPeer{out: sock.sender(src, remote.Addr()), s: s, h: header{toServer: true, v6: src.Is6(), src: src, dst: remote.Addr()}, tag: toServer, id: id}
	return &dialedShape{sock: sock, p: p, local: src, remote: remote}, nil
}

// ReadFromUDPAddrPort implements udp.PacketSocket.
func (d *dialedShape) ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error) {
	for {
		pkt, from, _, err := d.sock.read()
		if err != nil {
			return 0, netip.AddrPort{}, err
		}
		id, body := d.p.s.open(pkt)
		if len(body) == 0 || id != d.p.id || from != d.remote.Addr() {
			continue
		}
		return copy(b, body), d.remote, nil
	}
}

// WriteToUDPAddrPort implements udp.PacketSocket.
func (d *dialedShape) WriteToUDPAddrPort(b []byte, _ netip.AddrPort) (int, error) {
	return len(b), d.p.send([][]byte{b})
}

// WriteBatch implements udp.BatchSocket.
func (d *dialedShape) WriteBatch(pkts [][]byte, _ netip.AddrPort) error { return d.p.send(pkts) }

// LocalAddr implements udp.PacketSocket.
func (d *dialedShape) LocalAddr() net.Addr {
	return net.UDPAddrFromAddrPort(netip.AddrPortFrom(d.local, d.p.id))
}

// Close implements udp.PacketSocket.
func (d *dialedShape) Close() error { return d.sock.c.Close() }

// shapeServer is the server end. A peer is its address and flow, which
// stands in for the port.
type shapeServer struct {
	sock     *rawSocket
	s        *shape
	v6       bool
	port     uint16
	toClient uint16
	restore  func()
	mu       sync.RWMutex
	peers    map[netip.AddrPort]*shapedPeer
	swept    time.Time
	once     sync.Once
}

func listenShaped(ctx context.Context, name string, s *shape, v6 bool, local netip.Addr, port uint16, opts map[string]any) (*shapeServer, error) {
	quiet, err := transport.BoolOption(opts, "ignore_ping", false)
	if err != nil {
		return nil, err
	}
	toServer, toClient := shapeTags(name, port)
	sock, err := openRaw(ctx, s.proto, v6, local, shapeFilter(s, v6, true, toServer, 0))
	if err != nil {
		return nil, err
	}
	e := &shapeServer{sock: sock, s: s, v6: v6, port: port, toClient: toClient, peers: map[netip.AddrPort]*shapedPeer{}, swept: time.Now(), restore: func() {}}
	if quiet && s.echo && !v6 {
		if e.restore, err = ignorePing(); err != nil {
			_ = sock.c.Close()
			return nil, err
		}
	}
	return e, nil
}

// ignorePing stops the kernel from echoing every request, which would send
// all upload traffic back. The host then answers no ping while the listener
// is open, so it is opt-in.
func ignorePing() (func(), error) {
	old, err := os.ReadFile(pingSysctl)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(old)) != "0" {
		return func() {}, nil
	}
	if err := os.WriteFile(pingSysctl, []byte("1"), 0o600); err != nil {
		return nil, errors.Join(errors.New("icmp: cannot set icmp_echo_ignore_all for ignore_ping"), err)
	}
	return func() { _ = os.WriteFile(pingSysctl, []byte("0"), 0o600) }, nil
}

// ReadFromUDPAddrPort implements udp.PacketSocket.
func (e *shapeServer) ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error) {
	for {
		pkt, src, dst, err := e.sock.read()
		if err != nil {
			return 0, netip.AddrPort{}, err
		}
		id, body := e.s.open(pkt)
		if len(body) == 0 || id == 0 {
			continue
		}
		from := netip.AddrPortFrom(src, id)
		now := time.Now()
		e.sweep(now)
		e.mu.RLock()
		p := e.peers[from]
		e.mu.RUnlock()
		if p == nil {
			p = &shapedPeer{out: e.sock.sender(dst, src), s: e.s, h: header{v6: e.v6, src: dst, dst: src}, tag: e.toClient, id: id}
			e.mu.Lock()
			if len(e.peers) >= maxFlows {
				e.mu.Unlock()
				continue
			}
			e.peers[from] = p
			e.mu.Unlock()
		}
		p.mu.Lock()
		p.used = now
		if e.s.echo {
			p.h.seq = uint32(pkt[6])<<8 | uint32(pkt[7])
		}
		p.mu.Unlock()
		return copy(b, body), from, nil
	}
}

func (e *shapeServer) sweep(now time.Time) {
	if now.Sub(e.swept) < sweepInterval {
		return
	}
	e.swept = now
	e.mu.Lock()
	for k, p := range e.peers {
		p.mu.Lock()
		idle := now.Sub(p.used)
		p.mu.Unlock()
		if idle > flowIdle {
			delete(e.peers, k)
		}
	}
	e.mu.Unlock()
}

// WriteToUDPAddrPort implements udp.PacketSocket.
func (e *shapeServer) WriteToUDPAddrPort(b []byte, to netip.AddrPort) (int, error) {
	return len(b), e.WriteBatch([][]byte{b}, to)
}

// WriteBatch implements udp.BatchSocket.
func (e *shapeServer) WriteBatch(pkts [][]byte, to netip.AddrPort) error {
	e.mu.RLock()
	p := e.peers[to]
	e.mu.RUnlock()
	if p == nil {
		return errNoFlow
	}
	return p.send(pkts)
}

// LocalAddr implements udp.PacketSocket.
func (e *shapeServer) LocalAddr() net.Addr {
	a := e.sock.c.LocalAddr().(*net.IPAddr)
	return &net.UDPAddr{IP: a.IP, Port: int(e.port)}
}

// Close implements udp.PacketSocket.
func (e *shapeServer) Close() error {
	err := e.sock.c.Close()
	e.once.Do(e.restore)
	return err
}
