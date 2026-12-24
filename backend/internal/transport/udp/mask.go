package udp

import (
	"crypto/rand"
	"errors"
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
	look   *look // nil for none
	head   int   // its size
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
	l, err := lookFromOptions(opts)
	if err != nil {
		return nil, err
	}
	m, err := newMasker(secret, padMax)
	if err != nil || l == nil {
		return m, err
	}
	if m == nil {
		return nil, errors.New("udp: look needs mask")
	}
	m.look, m.head = l, l.size
	return m, nil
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
	n := maxDatagram - m.head - maskHeaderLen - m.padMax
	if m.look != nil && m.look.align > 0 {
		n -= m.look.align - 1
	}
	return n
}

// seal writes salt | ChaCha20(key, salt) XOR (pad_len | payload | zeros) into
// dst and returns the resulting slice. With a look its header comes first.
func (m *masker) seal(dst, payload []byte, st *lookState) ([]byte, error) {
	avail := maxDatagram - m.head - maskHeaderLen - len(payload)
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

	total := m.head + maskHeaderLen + len(payload) + padLen
	if m.look != nil && m.look.align > 0 {
		more := (m.look.align - total%m.look.align) % m.look.align
		if padLen+more <= min(avail, maxPadLimit) {
			total, padLen = total+more, padLen+more
		}
	}
	if cap(dst) < total {
		dst = make([]byte, total)
	} else {
		dst = dst[:total]
	}
	b := dst[m.head:]
	copy(b[:maskSaltSize], rnd[:maskSaltSize])
	b[maskSaltSize] = byte(padLen)
	copy(b[maskHeaderLen:], payload)
	clear(b[maskHeaderLen+len(payload):])

	c, err := chacha20.NewUnauthenticatedCipher(m.key[:], b[:maskSaltSize])
	if err != nil {
		return nil, err
	}
	c.XORKeyStream(b[maskSaltSize:], b[maskSaltSize:])
	if m.look != nil {
		m.look.put(dst, st, st.seq.Add(1))
	}
	return dst, nil
}

// open unmasks pkt into dst and returns the inner payload, or false if pkt is
// malformed or too short.
func (m *masker) open(dst, pkt []byte) ([]byte, bool) {
	if len(pkt) < m.head+maskHeaderLen+1 || m.look != nil && !m.look.first(pkt[0]) {
		return nil, false
	}
	pkt = pkt[m.head:]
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
