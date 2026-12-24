package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"

	"github.com/flynn/noise"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/sys/cpu"
)

// hasAES reports whether this processor computes AES-GCM itself. Without
// that it is slower than ChaCha20 and not constant-time.
var hasAES = (cpu.X86.HasAES && cpu.X86.HasPCLMULQDQ) || (cpu.ARM64.HasAES && cpu.ARM64.HasPMULL)

// aesEpoch is how many records one AES-GCM key seals. Its safety margin
// shrinks with use, far sooner than ChaCha20's, so long-lived paths move on
// to a new key; both ends read the epoch from the record number.
const aesEpoch = 1 << 22

var errNonceExhausted = errors.New("crypto: record numbers exhausted")

// Cipher seals or opens the records of one direction of a path. It is not
// safe for concurrent use.
type Cipher struct {
	next  uint64 // record number of the next Seal or Open
	nonce [chacha20poly1305.NonceSize]byte

	chacha cipher.AEAD // nil for AES

	key   [32]byte // AES: the keys of all epochs derive from it
	epoch [2]aesKey
}

type aesKey struct {
	n    uint64 // epoch number plus one
	aead cipher.AEAD
}

func newCipher(s *noise.CipherState, useAES bool) (*Cipher, error) {
	key := s.UnsafeKey()
	if useAES {
		return &Cipher{key: key}, nil
	}
	aead, err := chacha20poly1305.New(key[:])
	if err != nil {
		return nil, err
	}
	return &Cipher{chacha: aead}, nil
}

func (c *Cipher) aead(n uint64) cipher.AEAD {
	if c.chacha != nil {
		// As in Noise: 4 zero bytes and a little-endian counter.
		binary.LittleEndian.PutUint64(c.nonce[4:], n)
		return c.chacha
	}
	binary.BigEndian.PutUint64(c.nonce[4:], n)
	e := n/aesEpoch + 1
	slot := &c.epoch[e%2] // records of the previous epoch may still arrive
	if slot.n != e {
		h := sha256.New()
		h.Write([]byte("marmot aes-256-gcm"))
		h.Write(c.key[:])
		h.Write(binary.BigEndian.AppendUint64(nil, e))
		block, err := aes.NewCipher(h.Sum(nil))
		if err != nil {
			panic(err) // the key has a fixed, valid size
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			panic(err)
		}
		*slot = aesKey{n: e, aead: aead}
	}
	return slot.aead
}

// Seal appends the sealed plaintext to dst under the next record number.
func (c *Cipher) Seal(dst, plaintext []byte) ([]byte, error) {
	if c.next == math.MaxUint64 {
		return nil, errNonceExhausted
	}
	out := c.SealAt(dst, c.next, plaintext)
	c.next++
	return out, nil
}

// Open appends the opened record to dst if it carries the next number.
func (c *Cipher) Open(dst, sealed []byte) ([]byte, error) {
	if c.next == math.MaxUint64 {
		return nil, errNonceExhausted
	}
	out, err := c.OpenAt(dst, c.next, sealed)
	if err == nil {
		c.next++
	}
	return out, err
}

// SealAt is Seal with an explicit record number, for carriers that lose or
// reorder records. A number must never be used twice.
func (c *Cipher) SealAt(dst []byte, n uint64, plaintext []byte) []byte {
	aead := c.aead(n)
	return aead.Seal(dst, c.nonce[:], plaintext, nil)
}

// OpenAt is Open with an explicit record number.
func (c *Cipher) OpenAt(dst []byte, n uint64, sealed []byte) ([]byte, error) {
	aead := c.aead(n)
	return aead.Open(dst, c.nonce[:], sealed, nil)
}
