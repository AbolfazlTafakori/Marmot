package rawip

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/net/bpf"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/unix"

	"marmot/internal/socketbuf"
	"marmot/internal/transport"
)

const (
	readBatch  = 8
	writeBatch = 32
	maxPacket  = 64 << 10 // the kernel may coalesce segments of one flow
)

// rawSocket reads and writes the packets of one IP protocol. Only one
// goroutine may read.
type rawSocket struct {
	c   *net.IPConn
	p4  *ipv4.PacketConn
	p6  *ipv6.PacketConn
	in  []ipv4.Message
	n   int // messages of in still to hand out: in[at:n]
	at  int
	oob int
	ttl int // IP TTL of the last packet read() returned; 0 when unknown
}

// openRaw opens a raw socket for proto ("tcp", "icmp" or a number), bound to local if
// it is valid. filter runs in the kernel on what the socket would receive.
func openRaw(ctx context.Context, proto string, v6 bool, local netip.Addr, filter []bpf.Instruction) (*rawSocket, error) {
	network, laddr := "ip4:"+proto, "0.0.0.0"
	if v6 {
		network, laddr = "ip6:"+proto, "::"
		if proto == "icmp" {
			network = "ip6:ipv6-icmp"
		}
	}
	if local.IsValid() {
		laddr = local.String()
	}
	prog, err := bpf.Assemble(filter)
	if err != nil {
		return nil, err
	}
	lc := net.ListenConfig{Control: func(network, address string, rc syscall.RawConn) error {
		if err := attach(rc, prog); err != nil {
			return err
		}
		if local.IsValid() {
			return transport.FreebindControl(network, address, rc)
		}
		return nil
	}}
	pc, err := lc.ListenPacket(ctx, network, laddr)
	if err != nil {
		return nil, fmt.Errorf("rawip: open %s socket (needs CAP_NET_RAW): %w", network, err)
	}
	s := &rawSocket{c: pc.(*net.IPConn), in: make([]ipv4.Message, readBatch)}
	socketbuf.TuneLane(s.c)
	if v6 {
		s.p6 = ipv6.NewPacketConn(s.c)
		err = s.p6.SetControlMessage(ipv6.FlagDst, true)
		if err == nil && proto == "tcp" {
			err = s.p6.SetChecksum(true, 16)
		}
		s.oob = len(ipv6.NewControlMessage(ipv6.FlagDst))
	} else {
		s.p4 = ipv4.NewPacketConn(s.c)
		_ = s.p4.SetControlMessage(ipv4.FlagTTL, true)
	}
	if err != nil {
		_ = s.c.Close()
		return nil, err
	}
	for i := range s.in {
		s.in[i].Buffers = [][]byte{make([]byte, maxPacket)}
		s.in[i].OOB = make([]byte, s.oob)
	}
	return s, nil
}

func attach(rc syscall.RawConn, prog []bpf.RawInstruction) error {
	raw := make([]unix.SockFilter, len(prog))
	for i, p := range prog {
		raw[i] = unix.SockFilter{Code: p.Op, Jt: p.Jt, Jf: p.Jf, K: p.K}
	}
	var serr error
	err := rc.Control(func(fd uintptr) {
		serr = unix.SetsockoptSockFprog(int(fd), unix.SOL_SOCKET, unix.SO_ATTACH_FILTER,
			&unix.SockFprog{Len: uint16(len(raw)), Filter: &raw[0]})
	})
	if err != nil {
		return err
	}
	return serr
}

// read returns the next packet from its transport header on, valid until the
// next read, with its source and destination.
func (s *rawSocket) read() (b []byte, src, dst netip.Addr, err error) {
	for {
		for s.at < s.n {
			m := &s.in[s.at]
			s.at++
			b = m.Buffers[0][:m.N]
			if s.p4 != nil {
				hl := 0
				if len(b) >= 20 {
					hl = int(b[0]&15) * 4
				}
				if hl < 20 || hl > len(b) {
					continue
				}
				s.ttl = int(b[8])
				return b[hl:], netip.AddrFrom4([4]byte(b[12:16])), netip.AddrFrom4([4]byte(b[16:20])), nil
			}
			from, ok := m.Addr.(*net.IPAddr)
			if !ok {
				continue
			}
			src, _ = netip.AddrFromSlice(from.IP)
			var cm ipv6.ControlMessage
			if cm.Parse(m.OOB[:m.NN]) == nil {
				dst, _ = netip.AddrFromSlice(cm.Dst)
			}
			return b, src.Unmap(), dst.Unmap(), nil
		}
		s.at, s.n = 0, 0
		if s.p4 != nil {
			s.n, err = s.p4.ReadBatch(s.in, 0)
		} else {
			s.n, err = s.p6.ReadBatch(s.in, 0)
		}
		if err != nil {
			return nil, src, dst, err
		}
	}
}

// sender writes packets to one peer from one source address. It is not safe
// for concurrent use.
type sender struct {
	s    *rawSocket
	out  []ipv4.Message
	to   *net.IPAddr
	oob  []byte
	src  netip.Addr
	used int
}

func (s *rawSocket) sender(src, to netip.Addr) *sender {
	w := &sender{s: s, to: &net.IPAddr{IP: to.AsSlice()}, src: src, out: make([]ipv4.Message, writeBatch)}
	if s.p4 != nil {
		w.oob = (&ipv4.ControlMessage{Src: src.AsSlice()}).Marshal()
	} else {
		w.oob = (&ipv6.ControlMessage{Src: src.AsSlice()}).Marshal()
	}
	for i := range w.out {
		w.out[i].Buffers = [][]byte{make([]byte, 0, 2048)}
		w.out[i].Addr, w.out[i].OOB = w.to, w.oob
	}
	return w
}

// buffer returns the empty buffer of the next packet; add queues it filled.
func (w *sender) buffer() []byte { return w.out[w.used].Buffers[0][:0] }

func (w *sender) add(b []byte) error {
	w.out[w.used].Buffers[0] = b
	w.used++
	if w.used == len(w.out) {
		return w.flush()
	}
	return nil
}

func (w *sender) flush() error {
	ms := w.out[:w.used]
	w.used = 0
	for len(ms) > 0 {
		var n int
		var err error
		if w.s.p4 != nil {
			n, err = w.s.p4.WriteBatch(ms, 0)
		} else {
			n, err = w.s.p6.WriteBatch(ms, 0)
		}
		if err != nil {
			return err
		}
		ms = ms[n:]
	}
	return nil
}

// sendTTL writes one IPv4 packet with a chosen hop count, after flushing any
// pending ones. A low TTL lets a desync decoy expire before the real server
// while a nearby middlebox still reassembles it. IPv6 is left to the caller.
func (w *sender) sendTTL(b []byte, ttl int) error {
	if err := w.flush(); err != nil {
		return err
	}
	if w.s.p4 == nil {
		return nil
	}
	oob := (&ipv4.ControlMessage{Src: w.src.AsSlice(), TTL: ttl}).Marshal()
	_, err := w.s.p4.WriteBatch([]ipv4.Message{{Buffers: [][]byte{b}, Addr: w.to, OOB: oob}}, 0)
	return err
}

// sourceFor returns the address the kernel would use to reach remote.
func sourceFor(ctx context.Context, local netip.Addr, remote netip.Addr) (netip.Addr, error) {
	if local.IsValid() {
		return local, nil
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "udp", netip.AddrPortFrom(remote, 9).String())
	if err != nil {
		return netip.Addr{}, err
	}
	defer func() { _ = c.Close() }()
	return c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap(), nil
}

// guardPort holds a TCP port so that the kernel does not answer the segments
// of our flows with RST. A listening socket is found for them, and its filter
// drops every one before TCP sees it; without the socket each would be
// refused. This replaces the firewall rule such tunnels usually need, and
// fails if another service owns the port.
func guardPort(ctx context.Context, network, addr string) (net.Listener, error) {
	prog, err := bpf.Assemble([]bpf.Instruction{bpf.RetConstant{Val: 0}})
	if err != nil {
		return nil, err
	}
	lc := net.ListenConfig{Control: func(network, address string, rc syscall.RawConn) error {
		if err := attach(rc, prog); err != nil {
			return err
		}
		return transport.FreebindControl(network, address, rc)
	}}
	lc.SetMultipathTCP(false) // MPTCP sockets take no filter
	l, err := lc.Listen(ctx, network, addr)
	if err != nil {
		return nil, fmt.Errorf("rawip: hold TCP port (needs CAP_NET_ADMIN): %w", err)
	}
	return l, nil
}
