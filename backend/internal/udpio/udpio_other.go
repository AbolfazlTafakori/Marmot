//go:build !linux

package udpio

import "net"

// Reader reads datagrams from a UDP socket. It is not safe for concurrent use.
type Reader struct {
	c   *net.UDPConn
	buf []byte
	one [1]Packet
}

// NewReader returns a Reader of c.
func NewReader(c *net.UDPConn, _ bool) (*Reader, error) {
	return &Reader{c: c, buf: make([]byte, MaxDatagram)}, nil
}

// Read waits for datagrams and returns at least one.
func (r *Reader) Read() ([]Packet, error) {
	n, from, err := r.c.ReadFromUDPAddrPort(r.buf)
	if err != nil {
		return nil, err
	}
	r.one[0] = Packet{Data: r.buf[:n], From: from}
	return r.one[:], nil
}

// Batched reports whether Writer saves system calls.
const Batched = false

// Writer sends datagrams.
type Writer struct{ c *net.UDPConn }

// NewWriter returns a Writer on c.
func NewWriter(c *net.UDPConn) (*Writer, error) { return &Writer{c: c}, nil }

// ConnReader reads a connected socket.
type ConnReader struct {
	c   *net.UDPConn
	buf []byte
}

// NewConnReader returns a ConnReader of c.
func NewConnReader(c *net.UDPConn) (*ConnReader, error) {
	return &ConnReader{c: c, buf: make([]byte, MaxDatagram)}, nil
}

// Read calls fn with the next datagram; fn must not keep it.
func (r *ConnReader) Read(fn func([]byte) error) error {
	n, err := r.c.Read(r.buf)
	if err != nil {
		return err
	}
	return fn(r.buf[:n])
}
