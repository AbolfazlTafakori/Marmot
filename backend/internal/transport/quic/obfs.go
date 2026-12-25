package quic

import (
	"crypto/rand"
	"net"

	"golang.org/x/crypto/blake2s"
	"golang.org/x/crypto/chacha20"
)

// obfsConn hides that a UDP flow carries QUIC: every datagram is XORed with a
// ChaCha20 keystream under a per-datagram random nonce, which rides in front
// of it. A network that recognises QUIC's header sees random bytes. It is
// cover, not security; QUIC's own TLS 1.3 authenticates and encrypts the
// payload underneath (ADR-0025).
type obfsConn struct {
	net.PacketConn
	key [32]byte
}

const obfsNonce = 8 // random bytes before each datagram

func newObfsConn(c net.PacketConn, secret string) *obfsConn {
	return &obfsConn{PacketConn: c, key: blake2s.Sum256([]byte("marmot-quic-obfs-v1\x00" + secret))}
}

func (c *obfsConn) xor(dst, src, nonce []byte) error {
	var n [chacha20.NonceSize]byte
	copy(n[:], nonce)
	ciph, err := chacha20.NewUnauthenticatedCipher(c.key[:], n[:])
	if err != nil {
		return err
	}
	ciph.XORKeyStream(dst, src)
	return nil
}

// WriteTo masks b and sends the nonce in front of it.
func (c *obfsConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	out := make([]byte, obfsNonce+len(b))
	if _, err := rand.Read(out[:obfsNonce]); err != nil {
		return 0, err
	}
	if err := c.xor(out[obfsNonce:], b, out[:obfsNonce]); err != nil {
		return 0, err
	}
	if _, err := c.PacketConn.WriteTo(out, addr); err != nil {
		return 0, err
	}
	return len(b), nil
}

// ReadFrom unmasks a datagram, dropping one too short to carry a nonce.
func (c *obfsConn) ReadFrom(b []byte) (int, net.Addr, error) {
	buf := make([]byte, obfsNonce+len(b))
	for {
		n, addr, err := c.PacketConn.ReadFrom(buf)
		if err != nil {
			return 0, addr, err
		}
		if n < obfsNonce {
			continue // not one of ours
		}
		if err := c.xor(b[:n-obfsNonce], buf[obfsNonce:n], buf[:obfsNonce]); err != nil {
			return 0, addr, err
		}
		return n - obfsNonce, addr, nil
	}
}
