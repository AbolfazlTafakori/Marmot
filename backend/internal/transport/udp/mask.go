package udp

import (
	"crypto/rand"
	"fmt"

	"golang.org/x/crypto/blake2s"
	"golang.org/x/crypto/chacha20"

	"marmot/internal/transport"
)

const (
	maskSaltSize  = 12
	maskHeaderLen = maskSaltSize + 1 // salt + pad_len
	defaultPadMax = 32
	minSmallPad   = 16
	maxPadLimit   = 255
)

// masker obfuscates UDP datagrams with a per-packet random salt, ChaCha20
// keystream, and random trailing padding so neither the kind byte nor packet
// lengths leak to stateless DPI (ADR-0020).
type masker struct {
	key    [32]byte
	padMax int
}

func maskerFromOptions(opts map[string]any) (*masker, error) {
	secret, err := transport.StringOption(opts, "mask", "")
	if err != nil {
		return nil, err
	}
	padMax, err := transport.IntOption(opts, "pad_max", defaultPadMax)
	if err != nil {
		return nil, err
	}
	return newMasker(secret, padMax)
}

func newMasker(secret string, padMax int) (*masker, error) {
	if secret == "" {
		return nil, nil
	}
	if padMax < 0 || padMax > maxPadLimit {
		return nil, fmt.Errorf("udp: pad_max %d out of range 0..%d", padMax, maxPadLimit)
	}
	h, err := blake2s.New256(nil)
	if err != nil {
		return nil, err
	}
	_, _ = h.Write([]byte("marmot-udp-mask-v1"))
	_, _ = h.Write([]byte(secret))
	var m masker
	copy(m.key[:], h.Sum(nil))
	m.padMax = padMax
	return &m, nil
}

// maxPayload returns the largest unmasked datagram (kind + body) that still
// fits in maxDatagram when masked with up to padMax bytes of padding.
func (m *masker) maxPayload() int {
	return maxDatagram - maskHeaderLen - m.padMax
}

// seal writes salt | ChaCha20(key, salt) XOR (pad_len | payload | zeros) into
// dst and returns the resulting slice.
func (m *masker) seal(dst, payload []byte) ([]byte, error) {
	avail := maxDatagram - maskHeaderLen - len(payload)
	if avail < 0 {
		return nil, errTooLarge
	}
	maxPad := min(m.padMax, avail)
	minPad := 0
	if len(payload) < minSmallPad {
		minPad = min(minSmallPad, maxPad)
	}

	var rnd [maskSaltSize + 1]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return nil, err
	}
	padLen := 0
	if maxPad > minPad {
		padLen = minPad + int(rnd[maskSaltSize])%(maxPad-minPad+1)
	} else {
		padLen = minPad
	}

	total := maskHeaderLen + len(payload) + padLen
	if cap(dst) < total {
		dst = make([]byte, total)
	} else {
		dst = dst[:total]
	}
	copy(dst[:maskSaltSize], rnd[:maskSaltSize])
	dst[maskSaltSize] = byte(padLen)
	copy(dst[maskHeaderLen:], payload)
	clear(dst[maskHeaderLen+len(payload):])

	c, err := chacha20.NewUnauthenticatedCipher(m.key[:], dst[:maskSaltSize])
	if err != nil {
		return nil, err
	}
	c.XORKeyStream(dst[maskSaltSize:], dst[maskSaltSize:])
	return dst, nil
}

// open unmasks pkt into dst and returns the inner payload, or false if pkt is
// malformed or too short.
func (m *masker) open(dst, pkt []byte) ([]byte, bool) {
	if len(pkt) < maskHeaderLen+1 {
		return nil, false
	}
	plainLen := len(pkt) - maskSaltSize
	if cap(dst) < plainLen {
		dst = make([]byte, plainLen)
	} else {
		dst = dst[:plainLen]
	}
	c, err := chacha20.NewUnauthenticatedCipher(m.key[:], pkt[:maskSaltSize])
	if err != nil {
		return nil, false
	}
	c.XORKeyStream(dst, pkt[maskSaltSize:])
	padLen := int(dst[0])
	if 1+padLen >= plainLen {
		return nil, false
	}
	return dst[1 : plainLen-padLen], true
}
