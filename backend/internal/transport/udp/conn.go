package udp

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"marmot/internal/transport"
	"marmot/internal/udpio"
)

// conn is one peer of a udp socket: a handshake "stream" plus datagrams.
type conn struct {
	sock    PacketSocket
	raddr   netip.AddrPort
	own     bool                 // the dialer's own socket: closed with the conn
	mask    *masker              // optional wire obfuscation (ADR-0020)
	look    *lookState           // set if mask has a look
	forget  func(*conn)          // the listener's table entry
	touched bool                 // owned by the listener's readLoop
	out     batchWriter          // batched sends, nil if the socket has none
	batch   []*[maxDatagram]byte // send buffers, owned by the one batch writer
	pkts    [][]byte
	plain   []byte

	mu       sync.Mutex
	hs       [][]byte // handshake messages received, in order
	part     []byte   // the rest of a message being read
	recvSeq  int      // last handshake seq received, -1 none
	sendSeq  uint8
	lastHS   []byte // our last handshake datagram, resent until answered
	answered bool   // the peer answered (or records flow): stop resending
	hsReady  chan struct{}
	rdl      time.Time
	wdl      time.Time

	dg        *packetQueue
	closed    chan struct{}
	closeOnce sync.Once
	last      atomic.Int64 // unix nanoseconds of the last datagram received
}

var (
	_ transport.Conn         = (*conn)(nil)
	_ transport.Datagrammer  = (*conn)(nil)
	_ transport.DatagramOnly = (*conn)(nil)
	_ transport.Unpaced      = (*conn)(nil)
)

// PacketSocket carries one complete Marmot packet per read or write.
type PacketSocket interface {
	ReadFromUDPAddrPort([]byte) (int, netip.AddrPort, error)
	WriteToUDPAddrPort([]byte, netip.AddrPort) (int, error)
	LocalAddr() net.Addr
	Close() error
}

// BatchSocket is a PacketSocket that sends several packets to one peer in
// fewer system calls than one each.
type BatchSocket interface {
	PacketSocket
	WriteBatch(pkts [][]byte, to netip.AddrPort) error
}

type batchWriter interface {
	Write(pkts [][]byte, to netip.AddrPort) error
}

type socketBatch struct{ BatchSocket }

func (s socketBatch) Write(pkts [][]byte, to netip.AddrPort) error { return s.WriteBatch(pkts, to) }

// DialSocket runs the udp protocol to remote over sock, which it owns from
// now on. Carriers that only change what a packet looks like on the wire
// (rawip, dns) build on it and inherit masking, pacing and FEC. The remote
// must be exactly what sock reports as the sender.
func DialSocket(sock PacketSocket, remote netip.AddrPort, opts map[string]any) (transport.Conn, error) {
	mask, err := maskerFromOptions(opts)
	if err != nil {
		return nil, err
	}
	c := newConn(sock, netip.AddrPortFrom(remote.Addr().Unmap(), remote.Port()), true, mask, nil)
	go c.readOwn()
	return batched(c, newWriter(sock)), nil
}

// ListenSocket accepts udp protocol peers on sock, which it owns on success.
func ListenSocket(sock PacketSocket, opts map[string]any) (transport.Listener, error) {
	mask, err := maskerFromOptions(opts)
	if err != nil {
		return nil, err
	}
	return listenOn(sock, mask), nil
}

// A pacedPath delegates the UDP handshake without inheriting Unpaced.
// Its underlying carrier already applies congestion control.
type pacedPath struct{ packetPath }
type packetPath interface {
	transport.Conn
	transport.Datagrammer
	transport.DatagramOnly
	SetDeadline(time.Time) error
}

var _ transport.DatagramOnly = (*pacedPath)(nil)

// NewPacedPacketPath takes ownership of an already paired, paced datagram socket.
// The same handshake sequencing and retry rules apply to every carrier.
func NewPacedPacketPath(sock PacketSocket, remote netip.AddrPort) transport.Conn {
	c := newConn(sock, netip.AddrPortFrom(remote.Addr().Unmap(), remote.Port()), true, nil, nil)
	go c.readOwn()
	return &pacedPath{c}
}

func newConn(sock PacketSocket, raddr netip.AddrPort, own bool, mask *masker, forget func(*conn)) *conn {
	c := &conn{sock: sock, raddr: raddr, own: own, mask: mask, forget: forget, recvSeq: -1,
		hsReady: make(chan struct{}, 1), dg: newPacketQueue(), closed: make(chan struct{})}
	if mask != nil && mask.look != nil {
		c.look = newLookState()
	}
	c.last.Store(time.Now().UnixNano())
	go c.resend()
	return c
}

// readOwn reads the dialer's own socket.
func (c *conn) readOwn() {
	var plain [maxDatagram]byte
	handle := func(pkt []byte, from netip.AddrPort) {
		if netip.AddrPortFrom(from.Addr().Unmap(), from.Port()) == c.raddr && len(pkt) > 0 {
			if c.mask != nil {
				var ok bool
				pkt, ok = c.mask.open(plain[:0], pkt)
				if !ok {
					return
				}
			}
			c.receive(pkt)
		}
	}
	readSocket(c.sock, handle, c.dg.wake)
	c.end()
}

// readSocket hands every datagram of sock to handle until sock closes, and
// calls done after each group that arrived together.
func readSocket(sock PacketSocket, handle func([]byte, netip.AddrPort), done func()) {
	if uc, ok := sock.(*net.UDPConn); ok {
		if r, err := udpio.NewReader(uc, true); err == nil {
			for {
				pkts, err := r.Read()
				if err != nil {
					return
				}
				for i := range pkts {
					handle(pkts[i].Data, pkts[i].From)
				}
				done()
			}
		}
	}
	buf := make([]byte, readBuf)
	for {
		n, from, err := sock.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		handle(buf[:n], from)
		done()
	}
}

// receive handles one datagram from the peer.
func (c *conn) receive(d []byte) {
	c.last.Store(time.Now().UnixNano())
	switch d[0] {
	case kindHandshake:
		if len(d) < 2 {
			return
		}
		seq := int(d[1])
		c.mu.Lock()
		switch {
		case seq == c.recvSeq:
			// The peer missed our answer: send it again.
			last := c.lastHS
			c.mu.Unlock()
			if last != nil {
				_ = c.send(last)
			}
			return
		case c.recvSeq >= 0 && seq != (c.recvSeq+1)%256:
			c.mu.Unlock()
			return
		}
		c.recvSeq = seq
		c.answered = true
		c.hs = append(c.hs, append([]byte(nil), d[2:]...))
		c.mu.Unlock()
		select {
		case c.hsReady <- struct{}{}:
		default:
		}
	case kindRecord:
		c.mu.Lock()
		c.answered = true
		c.mu.Unlock()
		c.dg.add(append([]byte(nil), d[1:]...))
	case kindClose:
		c.end()
	}
}

// resend repeats our last handshake datagram until the peer answers or
// the handshake time is over.
func (c *conn) resend() {
	t := time.NewTicker(hsRetry)
	defer t.Stop()
	deadline := time.After(hsTimeout)
	for {
		select {
		case <-c.closed:
			return
		case <-deadline:
			return
		case <-t.C:
		}
		c.mu.Lock()
		last, answered := c.lastHS, c.answered
		c.mu.Unlock()
		if last != nil && !answered {
			_ = c.send(last)
		}
	}
}

func (c *conn) send(b []byte) error {
	select {
	case <-c.closed:
		return errClosed
	default:
	}
	if c.mask != nil {
		var buf [maxDatagram]byte
		masked, err := c.mask.seal(buf[:0], b, c.look)
		if err != nil {
			return err
		}
		_, err = c.sock.WriteToUDPAddrPort(masked, c.raddr)
		return err
	}
	_, err := c.sock.WriteToUDPAddrPort(b, c.raddr)
	return err
}

// Read returns handshake bytes from the peer.
func (c *conn) Read(b []byte) (int, error) {
	for {
		c.mu.Lock()
		if len(c.part) == 0 && len(c.hs) > 0 {
			c.part, c.hs = c.hs[0], c.hs[1:]
		}
		if len(c.part) > 0 {
			n := copy(b, c.part)
			c.part = c.part[n:]
			c.mu.Unlock()
			return n, nil
		}
		dl := c.rdl
		c.mu.Unlock()
		if err := c.waitHandshake(dl); err != nil {
			return 0, err
		}
	}
}

// waitHandshake waits for a handshake message, a deadline change or the
// end of the connection.
func (c *conn) waitHandshake(dl time.Time) error {
	var timeout <-chan time.Time
	if !dl.IsZero() {
		d := time.Until(dl)
		if d <= 0 {
			return errTimeout{}
		}
		t := time.NewTimer(d)
		defer t.Stop()
		timeout = t.C
	}
	select {
	case <-c.hsReady:
		return nil
	case <-timeout:
		return errTimeout{}
	case <-c.closed:
		return errClosed
	}
}

// Write sends one handshake message; it is resent until answered.
func (c *conn) Write(b []byte) (int, error) {
	maxHS := maxDatagram
	if c.mask != nil {
		maxHS = c.mask.maxPayload()
	}
	if len(b)+2 > maxHS {
		return 0, errTooLarge
	}
	c.mu.Lock()
	d := append([]byte{kindHandshake, c.sendSeq}, b...)
	c.sendSeq++
	c.lastHS, c.answered = d, false
	c.mu.Unlock()
	if err := c.send(d); err != nil {
		return 0, err
	}
	return len(b), nil
}

// SetDeadline bounds handshake reads (writes never block).
func (c *conn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	c.rdl, c.wdl = t, t
	c.mu.Unlock()
	select {
	case c.hsReady <- struct{}{}: // let a waiting Read see the new deadline
	default:
	}
	return nil
}

// Close tells the peer and ends the connection.
func (c *conn) Close() error {
	select {
	case <-c.closed:
	default:
		_ = c.send([]byte{kindClose})
	}
	c.end()
	return nil
}

func (c *conn) end() {
	c.closeOnce.Do(func() {
		close(c.closed)
		if c.own {
			_ = c.sock.Close()
		}
		if c.forget != nil {
			c.forget(c)
		}
	})
}

func (c *conn) idle() time.Duration { return time.Since(time.Unix(0, c.last.Load())) }

func (c *conn) LocalAddr() net.Addr  { return c.sock.LocalAddr() }
func (c *conn) RemoteAddr() net.Addr { return net.UDPAddrFromAddrPort(c.raddr) }

// DatagramsEnabled implements transport.Datagrammer.
func (c *conn) DatagramsEnabled() bool { return true }

// MaxDatagramSize implements transport.Datagrammer: one byte goes to the
// kind, plus any masking and padding overhead.
func (c *conn) MaxDatagramSize() int {
	if c.mask != nil {
		return c.mask.maxPayload() - 1
	}
	return maxDatagram - 1
}

// SendDatagram implements transport.Datagrammer.
func (c *conn) SendDatagram(b []byte) error {
	if len(b) > c.MaxDatagramSize() {
		return errTooLarge
	}
	var buf [maxDatagram]byte
	buf[0] = kindRecord
	copy(buf[1:], b)
	return c.send(buf[:1+len(b)])
}

// batchedConn is a conn whose socket sends batches (transport.DatagramBatcher).
type batchedConn struct{ *conn }

var _ transport.DatagramBatcher = batchedConn{}

// SendDatagrams must not be called concurrently with itself; the record
// layer serializes writers.
func (c batchedConn) SendDatagrams(pkts [][]byte) error {
	select {
	case <-c.closed:
		return errClosed
	default:
	}
	for len(c.batch) < len(pkts) {
		c.batch = append(c.batch, new([maxDatagram]byte))
	}
	c.pkts = c.pkts[:0]
	for i, b := range pkts {
		if len(b) > c.MaxDatagramSize() {
			return errTooLarge
		}
		out := c.batch[i][:0]
		if c.mask == nil {
			out = append(append(out, kindRecord), b...)
		} else {
			var err error
			c.plain = append(append(c.plain[:0], kindRecord), b...)
			if out, err = c.mask.seal(out, c.plain, c.look); err != nil {
				return err
			}
		}
		c.pkts = append(c.pkts, out)
	}
	return c.out.Write(c.pkts, c.raddr)
}

// batched gives c batched sends if the platform has them.
func batched(c *conn, w batchWriter) transport.Conn {
	if w == nil {
		return c
	}
	c.out = w
	return batchedConn{c}
}

// newWriter returns nil where batches save nothing.
func newWriter(sock PacketSocket) batchWriter {
	if b, ok := sock.(BatchSocket); ok {
		return socketBatch{b}
	}
	uc, ok := sock.(*net.UDPConn)
	if !ok || !udpio.Batched {
		return nil
	}
	w, err := udpio.NewWriter(uc)
	if err != nil {
		return nil
	}
	return w
}

// ReceiveDatagram implements transport.Datagrammer.
func (c *conn) ReceiveDatagram(ctx context.Context) ([]byte, error) {
	for {
		if d, ok := c.dg.take(); ok {
			return d, nil
		}
		select {
		case <-c.dg.ready:
		case <-c.closed:
			return nil, errClosed
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Queued implements transport.Queuer.
func (c *conn) Queued() int { return c.dg.len() }

// DatagramOnly implements transport.DatagramOnly.
func (c *conn) DatagramOnly() {}

// Unpaced implements transport.Unpaced.
func (c *conn) Unpaced() {}

var errTooLarge = &net.OpError{Op: "write", Net: "udp", Err: errDatagramTooLarge{}}

type errDatagramTooLarge struct{}

func (errDatagramTooLarge) Error() string { return "datagram larger than 1,200 bytes" }
