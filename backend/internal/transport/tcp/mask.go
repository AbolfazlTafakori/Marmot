package tcp

import (
	"crypto/rand"
	"io"
	"net"
	"sync"

	"golang.org/x/crypto/blake2s"
	"golang.org/x/crypto/chacha20"

	"marmot/internal/transport"
)

const (
	maskSaltSize = 12
	minInitPad   = 16
	maxInitPad   = 112
)

// maskConn wraps a TCP stream in a directional ChaCha20 keystream with a
// per-connection random salt and random initial handshake padding ("Stealth+"),
// hiding record lengths and Noise ephemeral keys from DPI (ADR-0020).
// NetConn returns the connection below the mask.
func (c *maskConn) NetConn() net.Conn { return c.Conn }

type maskConn struct {
	net.Conn
	key [32]byte

	rmu   sync.Mutex
	rciph *chacha20.Cipher
	rinit bool
	rpad  [256]byte

	wmu   sync.Mutex
	wciph *chacha20.Cipher
	winit bool
}

// maskOptions reads the mask secret and whether to frame as TLS records.
func maskOptions(opts map[string]any) (key [32]byte, masked, record, text bool, err error) {
	key, masked, err = maskKeyFromOptions(opts)
	if err != nil || !masked {
		return key, masked, false, false, err
	}
	record, err = transport.BoolOption(opts, "tls_record", false)
	if err != nil {
		return key, masked, record, false, err
	}
	text, err = transport.BoolOption(opts, "text", false)
	return key, masked, record, text, err
}

func maskKeyFromOptions(opts map[string]any) ([32]byte, bool, error) {
	var zero [32]byte
	secret, err := transport.StringOption(opts, "mask", "")
	if err != nil || secret == "" {
		return zero, false, err
	}
	h, err := blake2s.New256(nil)
	if err != nil {
		return zero, false, err
	}
	_, _ = h.Write([]byte("marmot-tcp-mask-v1"))
	_, _ = h.Write([]byte(secret))
	var key [32]byte
	copy(key[:], h.Sum(nil))
	return key, true, nil
}

func wrapMask(c net.Conn, key [32]byte, record, text bool) transport.Conn {
	if text {
		c = newTextConn(c)
	} else if record {
		c = &recordConn{Conn: c}
	}
	return &maskConn{Conn: c, key: key}
}

func (c *maskConn) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()

	if !c.winit {
		var rnd [maskSaltSize + 1]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return 0, err
		}
		ciph, err := chacha20.NewUnauthenticatedCipher(c.key[:], rnd[:maskSaltSize])
		if err != nil {
			return 0, err
		}
		padLen := minInitPad + int(rnd[maskSaltSize])%(maxInitPad-minInitPad+1)
		frame := make([]byte, maskSaltSize+1+padLen+len(p))
		copy(frame[:maskSaltSize], rnd[:maskSaltSize])
		frame[maskSaltSize] = byte(padLen)
		copy(frame[maskSaltSize+1+padLen:], p)
		ciph.XORKeyStream(frame[maskSaltSize:], frame[maskSaltSize:])

		if _, err := c.Conn.Write(frame); err != nil {
			return 0, err
		}
		c.wciph = ciph
		c.winit = true
		return len(p), nil
	}

	buf := make([]byte, len(p))
	c.wciph.XORKeyStream(buf, p)
	if _, err := c.Conn.Write(buf); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *maskConn) Read(p []byte) (int, error) {
	c.rmu.Lock()
	defer c.rmu.Unlock()

	if !c.rinit {
		var salt [maskSaltSize]byte
		if _, err := io.ReadFull(c.Conn, salt[:]); err != nil {
			return 0, err
		}
		ciph, err := chacha20.NewUnauthenticatedCipher(c.key[:], salt[:])
		if err != nil {
			return 0, err
		}
		var padHdr [1]byte
		if _, err := io.ReadFull(c.Conn, padHdr[:]); err != nil {
			return 0, err
		}
		ciph.XORKeyStream(padHdr[:], padHdr[:])
		padLen := int(padHdr[0])
		if padLen > 0 {
			if _, err := io.ReadFull(c.Conn, c.rpad[:padLen]); err != nil {
				return 0, err
			}
			ciph.XORKeyStream(c.rpad[:padLen], c.rpad[:padLen])
		}
		c.rciph = ciph
		c.rinit = true
	}

	n, err := c.Conn.Read(p)
	if n > 0 {
		c.rciph.XORKeyStream(p[:n], p[:n])
	}
	return n, err
}
