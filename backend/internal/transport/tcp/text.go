package tcp

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"io"
	"net"
	"sync"
)

// textConn writes a byte stream as printable text: each write of the
// already-masked bytes becomes one base64 "line" in a text-friendly
// alphabet, so a network that flags high-entropy or non-printable streams
// sees lines of text like a log (ADR-0020). It is cover, not security; the
// mask above keeps the bytes hidden. A newline separates lines and never
// appears inside one, so each decodes on its own.
type textConn struct {
	net.Conn
	enc  *base64.Encoding
	wmu  sync.Mutex
	rmu  sync.Mutex
	br   *bufio.Reader
	rest []byte // decoded bytes of the current line not yet returned
}

// textAlphabet has 64 characters and no base64 punctuation or newline.
const textAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789.-"

func newTextConn(c net.Conn) *textConn {
	return &textConn{Conn: c, enc: base64.NewEncoding(textAlphabet).WithPadding(base64.NoPadding), br: bufio.NewReader(c)}
}

func (c *textConn) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	line := make([]byte, c.enc.EncodedLen(len(p))+1)
	c.enc.Encode(line, p)
	line[len(line)-1] = '\n'
	if _, err := c.Conn.Write(line); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *textConn) Read(p []byte) (int, error) {
	c.rmu.Lock()
	defer c.rmu.Unlock()
	for len(c.rest) == 0 {
		line, err := c.br.ReadBytes('\n')
		if token := bytes.TrimRight(line, "\n"); len(token) > 0 {
			dec := make([]byte, c.enc.DecodedLen(len(token)))
			n, derr := c.enc.Decode(dec, token)
			if derr != nil {
				return 0, io.ErrUnexpectedEOF
			}
			c.rest = dec[:n]
		}
		if err != nil && len(c.rest) == 0 {
			return 0, err
		}
		if err != nil {
			break
		}
	}
	n := copy(p, c.rest)
	c.rest = c.rest[n:]
	return n, nil
}
