package tcp

import (
	"encoding/binary"
	"io"
	"net"
	"sync"
)

// recordConn frames a byte stream as TLS 1.2 application-data records, so a
// network that flags high-entropy streams sees what looks like a TLS session
// instead (ADR-0020). It carries no TLS and no security; the mask above it
// still hides the bytes. Marmot's security stays in the Noise layer.
type recordConn struct {
	net.Conn
	wmu  sync.Mutex
	rmu  sync.Mutex
	rest []byte // payload of the record being read
	hdr  [recordHeader]byte
}

const (
	recordHeader = 5
	recordMax    = 16384
)

// NetConn returns the connection below the records.
func (c *recordConn) NetConn() net.Conn { return c.Conn }

func (c *recordConn) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	sent := 0
	for len(p) > 0 {
		n := min(len(p), recordMax)
		var frame [recordHeader]byte
		frame[0], frame[1], frame[2] = 0x17, 0x03, 0x03
		binary.BigEndian.PutUint16(frame[3:], uint16(n))
		if _, err := c.Conn.Write(append(frame[:], p[:n]...)); err != nil {
			return sent, err
		}
		sent += n
		p = p[n:]
	}
	return sent, nil
}

func (c *recordConn) Read(p []byte) (int, error) {
	c.rmu.Lock()
	defer c.rmu.Unlock()
	if len(c.rest) == 0 {
		if _, err := io.ReadFull(c.Conn, c.hdr[:]); err != nil {
			return 0, err
		}
		n := int(binary.BigEndian.Uint16(c.hdr[3:]))
		if c.hdr[0] != 0x17 || n == 0 || n > recordMax {
			return 0, io.ErrUnexpectedEOF
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(c.Conn, buf); err != nil {
			return 0, err
		}
		c.rest = buf
	}
	n := copy(p, c.rest)
	c.rest = c.rest[n:]
	return n, nil
}
