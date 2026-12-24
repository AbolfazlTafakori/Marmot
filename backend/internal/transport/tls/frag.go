package tls

import (
	"bytes"
	"encoding/binary"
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
	sni       string // split the ClientHello here, "" for no split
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
	splitSNI, err := transport.BoolOption(opts, "frag_sni", false)
	if err != nil {
		return nil, err
	}
	sni := ""
	if splitSNI {
		if sni, err = transport.StringOption(opts, "sni", ""); err != nil {
			return nil, err
		}
	}
	if fragBytes == 0 && sni == "" {
		return c, nil
	}
	fragDelay, err := transport.DurationOption(opts, "frag_delay", 0)
	if err != nil {
		return nil, err
	}
	if fragDelay < 0 {
		return nil, fmt.Errorf("tls: frag_delay must be non-negative")
	}
	return &fragConn{Conn: c, fragBytes: fragBytes, fragDelay: fragDelay, sni: sni}, nil
}

func (c *fragConn) Write(p []byte) (int, error) {
	if c.done {
		return c.Conn.Write(p)
	}
	c.done = true
	parts := splitHello(p, c.sni)
	for i, part := range parts {
		for len(part) > 0 {
			n := len(part)
			if c.fragBytes > 0 {
				n = min(n, c.fragBytes)
			}
			if _, err := c.Conn.Write(part[:n]); err != nil {
				return 0, err // a broken ClientHello cannot be continued
			}
			part = part[n:]
			if (len(part) > 0 || i < len(parts)-1) && c.fragDelay > 0 {
				time.Sleep(c.fragDelay)
			}
		}
	}
	return len(p), nil
}

// splitHello cuts a ClientHello inside its server name and puts the halves
// in two TLS records. Boxes that reassemble TCP but expect the whole message
// in one record never see the name; TLS allows it (RFC 8446, 5.1).
func splitHello(p []byte, sni string) [][]byte {
	const head = 5
	at := -1
	if sni != "" && len(p) > head && p[0] == 22 && head+int(binary.BigEndian.Uint16(p[3:])) == len(p) {
		at = bytes.Index(p, []byte(sni))
	}
	if at <= head {
		return [][]byte{p}
	}
	at += max(1, len(sni)/2)
	record := func(body []byte) []byte {
		r := append(make([]byte, 0, head+len(body)), p[:3]...)
		r = binary.BigEndian.AppendUint16(r, uint16(len(body))) //nolint:gosec // part of one record
		return append(r, body...)
	}
	return [][]byte{record(p[head:at]), record(p[at:])}
}
