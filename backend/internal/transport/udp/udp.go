// Package udp is the plain UDP transport (ADR-0016): session v2 records in
// UDP datagrams, paced and congestion-controlled by the session itself,
// so random loss that FEC repairs does not slow the path as QUIC's Cubic
// does.
//
// Each datagram starts with a kind byte. The Noise handshake runs over a
// tiny request/reply retransmission scheme exposed as the Conn's stream;
// after it, only records and close travel.
package udp

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"syscall"
	"time"

	"marmot/internal/socketbuf"
	"marmot/internal/transport"
)

// Name is the registered transport name.
const Name = "udp"

// Datagram kinds.
const (
	kindHandshake = 1
	kindRecord    = 2
	kindClose     = 3
)

const (
	maxDatagram = 1200 // as for QUIC: safe on any path
	hsRetry     = 250 * time.Millisecond
	hsTimeout   = 10 * time.Second
	idleTimeout = 60 * time.Second
	maxConns    = 1024
	recvQueue   = 2048 // more than one batched read can deliver
	readBuf     = 64 << 10
)

// errClosed is returned once a connection has ended.
var errClosed = net.ErrClosed

func init() { transport.Register(Transport{}) }

// Transport is plain UDP, optionally obfuscated with mask and pad_max
// options (ADR-0020).
type Transport struct{}

// Name implements transport.Transport.
func (Transport) Name() string { return Name }

// Kind implements transport.Transport.
func (Transport) Kind() transport.Kind { return transport.Datagram }

// Dial implements transport.Transport: a connection with its own socket,
// bound to local when it is valid.
func (Transport) Dial(ctx context.Context, ep transport.Endpoint, local netip.Addr) (transport.Conn, error) {
	mask, err := maskerFromOptions(ep.Options)
	if err != nil {
		return nil, err
	}
	laddr := &net.UDPAddr{}
	if local.IsValid() {
		laddr = net.UDPAddrFromAddrPort(netip.AddrPortFrom(local, 0))
	}
	dscp, err := dscpControl(ep.Options)
	if err != nil {
		return nil, err
	}
	lc := net.ListenConfig{Control: transport.ChainControl(transport.FreebindControl, dscp)}
	pc, err := lc.ListenPacket(ctx, "udp", laddr.String())
	if err != nil {
		return nil, fmt.Errorf("udp: bind %v: %w", laddr, err)
	}
	sock := pc.(*net.UDPConn)
	socketbuf.TuneLane(sock)
	raddr := netip.AddrPortFrom(ep.Addr.Addr().Unmap(), ep.Addr.Port())
	c := newConn(sock, raddr, true, mask, nil)
	go c.readOwn()
	return batched(c, newWriter(sock)), nil
}

// Listen implements transport.Transport.
func (Transport) Listen(ctx context.Context, cfg transport.ListenConfig) (transport.Listener, error) {
	mask, err := maskerFromOptions(cfg.Options)
	if err != nil {
		return nil, err
	}
	dscp, err := dscpControl(cfg.Options)
	if err != nil {
		return nil, err
	}
	lc := net.ListenConfig{Control: dscp}
	pc, err := lc.ListenPacket(ctx, "udp", cfg.Addr.String())
	if err != nil {
		return nil, err
	}
	sock := pc.(*net.UDPConn)
	socketbuf.TuneLane(sock)
	return listenOn(sock, mask), nil
}

func listenOn(sock PacketSocket, mask *masker) *listener {
	l := &listener{sock: sock, mask: mask, conns: map[netip.AddrPort]*conn{},
		accept: make(chan *conn, 64), done: make(chan struct{})}
	l.out = newWriter(sock)
	l.wg.Add(2)
	go l.readLoop()
	go l.reap()
	return l
}

// listener tells peers apart by address and port on one socket.
type listener struct {
	sock    PacketSocket
	out     batchWriter       // shared by every connection, nil if the socket has none
	plain   [maxDatagram]byte // readLoop's unmasking buffer
	mask    *masker
	touched []*conn // got datagrams of the group being read; readLoop only
	mu      sync.Mutex
	conns   map[netip.AddrPort]*conn
	accept  chan *conn
	done    chan struct{}
	once    sync.Once
	wg      sync.WaitGroup
}

func (l *listener) readLoop() {
	defer l.wg.Done()
	readSocket(l.sock, l.receive, func() {
		for _, c := range l.touched {
			c.touched = false
			c.dg.wake()
		}
		clear(l.touched)
		l.touched = l.touched[:0]
	})
}

// receive hands one datagram to its connection; only readLoop calls it.
func (l *listener) receive(pkt []byte, from netip.AddrPort) {
	if len(pkt) == 0 {
		return
	}
	if l.mask != nil {
		var ok bool
		if pkt, ok = l.mask.open(l.plain[:0], pkt); !ok {
			return
		}
	}
	from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
	l.mu.Lock()
	c := l.conns[from]
	if c == nil && pkt[0] == kindHandshake && len(l.conns) < maxConns {
		c = newConn(l.sock, from, false, l.mask, l.forget)
		l.conns[from] = c
		select {
		case l.accept <- c:
		default: // nobody accepts fast enough: drop it
			delete(l.conns, from)
			c = nil
		}
	}
	l.mu.Unlock()
	if c != nil {
		c.receive(pkt)
		if !c.touched {
			c.touched = true
			l.touched = append(l.touched, c)
		}
	}
}

// reap closes connections that have been silent for idleTimeout.
func (l *listener) reap() {
	defer l.wg.Done()
	t := time.NewTicker(idleTimeout / 6)
	defer t.Stop()
	for {
		select {
		case <-l.done:
			return
		case <-t.C:
		}
		l.mu.Lock()
		var idle []*conn
		for _, c := range l.conns {
			if c.idle() > idleTimeout {
				idle = append(idle, c)
			}
		}
		l.mu.Unlock()
		for _, c := range idle {
			_ = c.Close()
		}
	}
}

func (l *listener) forget(c *conn) {
	l.mu.Lock()
	if l.conns[c.raddr] == c {
		delete(l.conns, c.raddr)
	}
	l.mu.Unlock()
}

// Accept implements transport.Listener.
func (l *listener) Accept() (transport.Conn, error) {
	select {
	case c := <-l.accept:
		return batched(c, l.out), nil
	case <-l.done:
		return nil, errClosed
	}
}

// Close implements transport.Listener: the socket closes, and with it
// every connection on it.
func (l *listener) Close() error {
	l.once.Do(func() {
		close(l.done)
		_ = l.sock.Close()
	})
	l.wg.Wait()
	l.mu.Lock()
	all := make([]*conn, 0, len(l.conns))
	for _, c := range l.conns {
		all = append(all, c)
	}
	l.mu.Unlock()
	for _, c := range all {
		c.end()
	}
	return nil
}

// Addr implements transport.Listener.
func (l *listener) Addr() net.Addr { return l.sock.LocalAddr() }

// errTimeout is returned by Read and Write after their deadline.
type errTimeout struct{}

func (errTimeout) Error() string   { return "udp: i/o timeout" }
func (errTimeout) Timeout() bool   { return true }
func (errTimeout) Temporary() bool { return true }

// dscpControl reads the optional dscp option and returns a socket-control hook
// that marks the lane's packets, or nil when the option is absent.
func dscpControl(opts map[string]any) (func(string, string, syscall.RawConn) error, error) {
	s, err := transport.StringOption(opts, "dscp", "")
	if err != nil || s == "" {
		return nil, err
	}
	v, ok := transport.ParseDSCP(s)
	if !ok {
		return nil, fmt.Errorf("udp: unknown dscp class %q", s)
	}
	return transport.DSCPControl(v), nil
}
