package tls

import (
	"fmt"
	"net"
	"time"

	"marmot/internal/transport"
)

const maxFragBytes = 512

// fragConn splits the initial TLS write (the ClientHello) into TCP chunks of
// at most fragBytes bytes to defeat stateless SNI inspection (ADR-0020). All
// subsequent writes pass straight through.
type fragConn struct {
	net.Conn
	fragBytes int
	fragDelay time.Duration
	done      bool
}

func wrapFrag(c net.Conn, opts map[string]any) (net.Conn, error) {
	fragBytes, err := transport.IntOption(opts, "frag_bytes", 0)
	if err != nil {
		return nil, err
	}
	if fragBytes < 0 || fragBytes > maxFragBytes {
		return nil, fmt.Errorf("tls: frag_bytes %d out of range 0..%d", fragBytes, maxFragBytes)
	}
	if fragBytes == 0 {
		return c, nil
	}
	fragDelay, err := transport.DurationOption(opts, "frag_delay", 0)
	if err != nil {
		return nil, err
	}
	if fragDelay < 0 {
		return nil, fmt.Errorf("tls: frag_delay must be non-negative")
	}
	return &fragConn{Conn: c, fragBytes: fragBytes, fragDelay: fragDelay}, nil
}

func (c *fragConn) Write(p []byte) (int, error) {
	if c.done || len(p) <= c.fragBytes {
		c.done = true
		return c.Conn.Write(p)
	}
	c.done = true
	written := 0
	for len(p) > 0 {
		n := min(c.fragBytes, len(p))
		nw, err := c.Conn.Write(p[:n])
		written += nw
		if err != nil {
			return written, err
		}
		p = p[n:]
		if len(p) > 0 && c.fragDelay > 0 {
			time.Sleep(c.fragDelay)
		}
	}
	return written, nil
}
