package tun

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/vishvananda/netlink"
	"golang.org/x/net/bpf"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/unix"

	"marmot/internal/socketbuf"
)

const (
	etherBatch     = 32
	etherKeepalive = 10 * time.Second // as routers send it, to show the link is up
	maxFrame       = 9000 + ethernetSize + 4
)

// ethernet serves an EoIP or EtherIP link: a TAP device whose frames travel
// in packets of a raw socket.
func (l Link) ethernet(o *owned) (<-chan error, error) {
	codec := etherCodec{eoip: l.Mode == "eoip", id: uint16(l.Key)}
	conn, err := l.etherSocket(codec)
	if err != nil {
		return nil, err
	}
	tap, err := openDevice(l.Name, unix.IFF_TAP)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	dev, err := netlink.LinkByName(l.Name)
	if err == nil {
		err = configureLink(dev, l.Local, l.Peer, l.Local.BitLen(), l.MTU, Routes{})
	}
	if err != nil {
		return nil, errors.Join(err, conn.Close(), tap.Close())
	}
	p := &etherPump{codec: codec, tap: tap, conn: conn}
	if l.Src.Is4() {
		p4 := ipv4.NewPacketConn(conn)
		p.read, p.write = p4.ReadBatch, p4.WriteBatch
	} else {
		p6 := ipv6.NewPacketConn(conn)
		p.read, p.write = p6.ReadBatch, p6.WriteBatch
	}
	failed, done := make(chan error, 3), make(chan struct{}, 3)
	stop := make(chan struct{})
	pumps := []func() error{p.out, p.in}
	if codec.eoip {
		pumps = append(pumps, func() error { return p.keepalive(stop) })
	}
	for _, pump := range pumps {
		go func() {
			failed <- pump()
			done <- struct{}{}
		}()
	}
	o.add(func() error {
		close(stop)
		err := errors.Join(conn.Close(), tap.Close())
		for range pumps {
			<-done
		}
		return err
	})
	return failed, nil
}

// etherSocket opens a raw socket that receives only the packets of this
// link: the kernel compares the peer and a filter the header.
func (l Link) etherSocket(c etherCodec) (*net.IPConn, error) {
	network := "ip4:97"
	if c.eoip {
		network = "ip4:47"
	}
	load := []bpf.Instruction{bpf.LoadMemShift{Off: 0}} // the length of the IPv4 header
	if l.Src.Is6() {
		network = "ip6:97"
		load = []bpf.Instruction{bpf.LoadConstant{Dst: bpf.RegX}} // which IPv6 sockets do not see
	}
	filter := slices.Concat(load, []bpf.Instruction{bpf.LoadIndirect{Off: 0, Size: 2}, bpf.JumpIf{Cond: bpf.JumpNotEqual, Val: etherIPMagic, SkipTrue: 1},
		bpf.RetConstant{Val: 1 << 18}, bpf.RetConstant{}})
	if c.eoip {
		id := uint32(c.id>>8 | c.id<<8)
		filter = slices.Concat(load, []bpf.Instruction{bpf.LoadIndirect{Off: 0, Size: 4}, bpf.JumpIf{Cond: bpf.JumpNotEqual, Val: eoipMagic, SkipTrue: 3},
			bpf.LoadIndirect{Off: 6, Size: 2}, bpf.JumpIf{Cond: bpf.JumpNotEqual, Val: id, SkipTrue: 1},
			bpf.RetConstant{Val: 1 << 18}, bpf.RetConstant{}})
	}
	prog, err := bpf.Assemble(filter)
	if err != nil {
		return nil, err
	}
	raw := make([]unix.SockFilter, len(prog))
	for i, p := range prog {
		raw[i] = unix.SockFilter{Code: p.Op, Jt: p.Jt, Jf: p.Jf, K: p.K}
	}
	d := net.Dialer{LocalAddr: &net.IPAddr{IP: l.Src.AsSlice()}, Control: func(_, _ string, rc syscall.RawConn) error {
		var serr error
		err := rc.Control(func(fd uintptr) {
			serr = unix.SetsockoptSockFprog(int(fd), unix.SOL_SOCKET, unix.SO_ATTACH_FILTER, &unix.SockFprog{Len: uint16(len(raw)), Filter: &raw[0]})
		})
		return errors.Join(err, serr)
	}}
	conn, err := d.DialContext(context.Background(), network, l.Dst.String())
	if err != nil {
		return nil, fmt.Errorf("raw socket (needs CAP_NET_RAW): %w", err)
	}
	ip := conn.(*net.IPConn)
	socketbuf.TuneLane(ip)
	return ip, nil
}

type etherPump struct {
	codec etherCodec
	tap   *os.File
	conn  *net.IPConn
	// Messages of both families have the same type.
	read, write func([]ipv4.Message, int) (int, error)
}

// out sends what the device has, in batches while it has more.
func (p *etherPump) out() error {
	raw, err := p.tap.SyscallConn()
	if err != nil {
		return err
	}
	head := p.codec.size()
	bufs := make([][]byte, etherBatch)
	msgs := make([]ipv4.Message, etherBatch)
	for i := range bufs {
		bufs[i] = make([]byte, head+maxFrame)
		msgs[i].Buffers = make([][]byte, 1)
	}
	for {
		n := 0
		var rerr error
		err := raw.Read(func(fd uintptr) bool {
			for n < etherBatch {
				size, err := unix.Read(int(fd), bufs[n][head:])
				switch {
				case errors.Is(err, unix.EINTR):
					continue
				case errors.Is(err, unix.EAGAIN):
					return n > 0
				case err != nil:
					rerr = err
					return true
				}
				p.codec.put(bufs[n], size)
				msgs[n].Buffers[0] = bufs[n][:head+size]
				n++
			}
			return true
		})
		if err := errors.Join(err, rerr); err != nil {
			return err
		}
		for sent := 0; sent < n; {
			k, err := p.write(msgs[sent:n], 0)
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			if err != nil { // no route for a moment, or too large: this packet is lost
				k = 1
			}
			sent += k
		}
	}
}

func (p *etherPump) in() error {
	msgs := make([]ipv4.Message, etherBatch)
	for i := range msgs {
		msgs[i].Buffers = [][]byte{make([]byte, 60+eoipHeader+maxFrame)}
	}
	v4 := p.conn.LocalAddr().(*net.IPAddr).IP.To4() != nil
	for {
		n, err := p.read(msgs, 0)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			time.Sleep(time.Millisecond) // an ICMP error about the peer
			continue
		}
		for i := range msgs[:n] {
			b := msgs[i].Buffers[0][:msgs[i].N]
			if v4 {
				if len(b) < 20 || int(b[0]&15)*4 > len(b) {
					continue
				}
				b = b[int(b[0]&15)*4:]
			}
			frame := p.codec.frame(b)
			if frame == nil {
				continue
			}
			if _, err := p.tap.Write(frame); err != nil && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.EIO) {
				return err
			}
		}
	}
}

func (p *etherPump) keepalive(stop <-chan struct{}) error {
	b := make([]byte, eoipHeader)
	p.codec.put(b, 0)
	t := time.NewTicker(etherKeepalive)
	defer t.Stop()
	for {
		_, _ = p.conn.Write(b)
		select {
		case <-stop:
			return nil
		case <-t.C:
		}
	}
}
