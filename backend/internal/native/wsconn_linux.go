package native

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6455 defines SHA-1 for the WebSocket accept key; not security.
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// wsConn frames a point-to-point link as a WebSocket, so a direct-tls tunnel
// looks like ordinary HTTPS web traffic on the wire (ADR-0025). It carries no
// security of its own; the pinned TLS underneath authenticates the peer. The
// framing is the small subset of RFC 6455 a tunnel needs: binary frames, the
// client masks, neither side fragments.
type wsConn struct {
	net.Conn
	br     *bufio.Reader
	client bool
	wmu    sync.Mutex
	rmu    sync.Mutex
	rest   []byte // payload of the current frame not yet returned
}

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// newWSConn does the upgrade handshake over c and returns the framed link.
func newWSConn(c net.Conn, client bool, host, path string) (*wsConn, error) {
	w := &wsConn{Conn: c, br: bufio.NewReader(c), client: client}
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	var err error
	if client {
		err = w.dialHandshake(host, path)
	} else {
		err = w.acceptHandshake()
	}
	if err != nil {
		return nil, err
	}
	if e := c.SetDeadline(time.Time{}); e != nil {
		return nil, e
	}
	return w, nil
}

func (w *wsConn) dialHandshake(host, path string) error {
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		return err
	}
	k := base64.StdEncoding.EncodeToString(key[:])
	req := "GET " + path + " HTTP/1.1\r\nHost: " + host + "\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Key: " + k + "\r\nSec-WebSocket-Version: 13\r\n\r\n"
	if _, err := io.WriteString(w.Conn, req); err != nil {
		return err
	}
	status, headers, err := readHead(w.br)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(status, "HTTP/1.1 101") || !strings.EqualFold(headers["upgrade"], "websocket") || headers["sec-websocket-accept"] != acceptKey(k) {
		return errors.New("ws: the peer did not complete the upgrade")
	}
	return nil
}

func (w *wsConn) acceptHandshake() error {
	status, headers, err := readHead(w.br)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(status, "GET ") || !strings.EqualFold(headers["upgrade"], "websocket") || headers["sec-websocket-key"] == "" {
		return errors.New("ws: not a WebSocket request")
	}
	resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + acceptKey(headers["sec-websocket-key"]) + "\r\n\r\n"
	_, err = io.WriteString(w.Conn, resp)
	return err
}

// readHead reads an HTTP request or status line and its headers.
func readHead(br *bufio.Reader) (string, map[string]string, error) {
	line, err := br.ReadString('\n')
	if err != nil {
		return "", nil, err
	}
	status := strings.TrimRight(line, "\r\n")
	headers := map[string]string{}
	for {
		h, err := br.ReadString('\n')
		if err != nil {
			return "", nil, err
		}
		h = strings.TrimRight(h, "\r\n")
		if h == "" {
			return status, headers, nil
		}
		k, v, ok := strings.Cut(h, ":")
		if ok {
			headers[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
}

func acceptKey(key string) string {
	h := sha1.Sum([]byte(key + wsGUID)) //nolint:gosec // RFC 6455 accept key, not security.
	return base64.StdEncoding.EncodeToString(h[:])
}

const wsBinary = 0x2

// Write sends one binary frame per call.
func (w *wsConn) Write(p []byte) (int, error) {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	var hdr [14]byte
	hdr[0] = 0x80 | wsBinary // FIN + binary
	n := 2
	mask := byte(0)
	if w.client {
		mask = 0x80
	}
	switch {
	case len(p) < 126:
		hdr[1] = mask | byte(len(p))
	case len(p) < 1<<16:
		hdr[1] = mask | 126
		binary.BigEndian.PutUint16(hdr[2:], uint16(len(p)))
		n = 4
	default:
		hdr[1] = mask | 127
		binary.BigEndian.PutUint64(hdr[2:], uint64(len(p)))
		n = 10
	}
	var body []byte
	if w.client {
		var key [4]byte
		if _, err := rand.Read(key[:]); err != nil {
			return 0, err
		}
		copy(hdr[n:], key[:])
		n += 4
		body = make([]byte, len(p))
		for i := range p {
			body[i] = p[i] ^ key[i&3]
		}
	} else {
		body = p
	}
	if _, err := w.Conn.Write(append(hdr[:n], body...)); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Read returns the payload of binary frames, skipping control frames.
func (w *wsConn) Read(p []byte) (int, error) {
	w.rmu.Lock()
	defer w.rmu.Unlock()
	for len(w.rest) == 0 {
		payload, opcode, err := w.frame()
		if err != nil {
			return 0, err
		}
		switch opcode {
		case wsBinary, 0x0:
			w.rest = payload
		case 0x8: // close
			return 0, io.EOF
		default: // ping, pong: ignore
		}
	}
	n := copy(p, w.rest)
	w.rest = w.rest[n:]
	return n, nil
}

// frame reads one WebSocket frame and returns its unmasked payload.
func (w *wsConn) frame() ([]byte, byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(w.br, h[:]); err != nil {
		return nil, 0, err
	}
	opcode := h[0] & 0x0f
	masked := h[1]&0x80 != 0
	length := uint64(h[1] & 0x7f)
	switch length {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(w.br, b[:]); err != nil {
			return nil, 0, err
		}
		length = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(w.br, b[:]); err != nil {
			return nil, 0, err
		}
		length = binary.BigEndian.Uint64(b[:])
	}
	if length > 1<<20 {
		return nil, 0, fmt.Errorf("ws: frame of %d bytes is too large", length)
	}
	var key [4]byte
	if masked {
		if _, err := io.ReadFull(w.br, key[:]); err != nil {
			return nil, 0, err
		}
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(w.br, payload); err != nil {
		return nil, 0, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= key[i&3]
		}
	}
	return payload, opcode, nil
}
