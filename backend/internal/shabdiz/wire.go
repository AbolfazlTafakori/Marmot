// Package shabdiz implements the version 1 fixed-destination datagram
// profile. Marmot remains responsible for reliability and path selection.
package shabdiz

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/flynn/noise"
	"golang.org/x/crypto/curve25519"
	"lukechampine.com/blake3"
)

const (
	maxFrame     = 1400
	payloadLimit = maxFrame - 35
)

type identity struct {
	keys      noise.DHKey
	peer, psk []byte
}

func readIdentity(dir *os.Root) (identity, error) {
	var id identity
	var values [3][]byte
	for i, name := range []string{"private.key", "peer.pub", "token"} {
		f, err := dir.Open(name)
		if err != nil {
			return id, err
		}
		data, err := io.ReadAll(io.LimitReader(f, 129))
		_ = f.Close()
		if err != nil || len(data) > 128 {
			return id, errors.New("invalid Shabdiz credential file")
		}
		text := strings.TrimSpace(string(data))
		value, err := base64.StdEncoding.Strict().DecodeString(text)
		if err != nil || len(value) != 32 || base64.StdEncoding.EncodeToString(value) != text || [32]byte(value) == [32]byte{} {
			return id, errors.New("invalid Shabdiz credential")
		}
		for _, prev := range values[:i] {
			if bytes.Equal(prev, value) {
				return id, errors.New("duplicate Shabdiz credential")
			}
		}
		values[i] = value
		if i == 2 {
			id.psk = make([]byte, 32)
			blake3.DeriveKey(id.psk, "rakhsh psk v1", []byte(text))
		}
	}
	pub, err := curve25519.X25519(values[0], curve25519.Basepoint)
	if err != nil {
		return id, err
	}
	id.keys = noise.DHKey{Public: pub, Private: values[0]}
	id.peer = values[1]
	return id, nil
}

func (id identity) handshake(client bool) (*noise.HandshakeState, error) {
	cfg := noise.Config{
		CipherSuite: noise.NewCipherSuite(noise.DH25519, noise.CipherAESGCM, noise.HashBLAKE2s),
		Pattern:     noise.HandshakeIK, Initiator: client, StaticKeypair: id.keys,
		PresharedKey: id.psk, PresharedKeyPlacement: 2, Prologue: []byte("shabdiz-v1")}
	if client {
		cfg.PeerStatic = id.peer
	}
	return noise.NewHandshakeState(cfg)
}

type parameters [12]byte

func propose() parameters {
	var p parameters
	p[0], p[11] = 1, 15
	rand.Read(p[1:9])
	if [8]byte(p[1:9]) == [8]byte{} {
		p[1] = 1
	}
	binary.BigEndian.PutUint16(p[9:11], payloadLimit)
	return p
}

func check(payload []byte) (parameters, error) {
	if len(payload) != 12 || payload[0] != 1 || [8]byte(payload[1:9]) == [8]byte{} || binary.BigEndian.Uint16(payload[9:]) < 508 {
		return parameters{}, errors.New("invalid Shabdiz session parameters")
	}
	return parameters(payload), nil
}

type direction struct {
	aead   cipher.AEAD
	prefix [4]byte
}

func newDirection(cs *noise.CipherState) (direction, error) {
	var d direction
	key := cs.UnsafeKey()
	defer clear(key[:])
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return d, err
	}
	d.aead, err = cipher.NewGCM(block)
	blake3.DeriveKey(d.prefix[:], "shabdiz-v1 nonce-prefix", key[:])
	return d, err
}

func (d direction) nonce(counter uint64) []byte {
	var n [12]byte
	copy(n[:4], d.prefix[:])
	binary.BigEndian.PutUint64(n[4:], counter)
	return n[:]
}

// The receive window advances only after successful authentication.
// Each direction is owned by a single goroutine.
type codec struct {
	cid           [8]byte
	tx, rx        direction
	sent, high    uint64
	recent, older uint64
	mtu           int
}

func newCodec(p parameters, tx, rx *noise.CipherState) (*codec, error) {
	a, err := newDirection(tx)
	if err != nil {
		return nil, err
	}
	b, err := newDirection(rx)
	if err != nil {
		return nil, err
	}
	return &codec{tx: a, rx: b, cid: [8]byte(p[1:9]), mtu: min(payloadLimit, int(binary.BigEndian.Uint16(p[9:])))}, nil
}

func (c *codec) seal(buf, plain []byte) ([]byte, error) {
	if c.sent >= 1<<32-1 || len(plain) > maxFrame-32 {
		return nil, errors.New("exceeded Shabdiz session or packet limit")
	}
	c.sent++
	buf = append(buf[:0], c.cid[:]...)
	hdr := buf
	hdr = binary.BigEndian.AppendUint64(hdr, c.sent)
	return c.tx.aead.Seal(hdr, c.tx.nonce(c.sent), plain, hdr), nil
}

func (c *codec) open(pkt []byte) []byte {
	if len(pkt) < 33 || len(pkt) > maxFrame || [8]byte(pkt) != c.cid {
		return nil
	}
	n := binary.BigEndian.Uint64(pkt[8:16])
	if n == 0 || n <= c.high && c.high-n >= 128 {
		return nil
	}
	plain, err := c.rx.aead.Open(pkt[16:16], c.rx.nonce(n), pkt[16:], pkt[:16])
	if err != nil {
		return nil
	}
	if n > c.high {
		delta := n - c.high
		if delta >= 64 {
			c.older = c.recent << (delta - 64)
		} else {
			c.older = c.older<<delta | c.recent>>(64-delta)
		}
		c.recent <<= delta
		c.high = n
	}
	diff := c.high - n
	word := &c.recent
	if diff >= 64 {
		word = &c.older
	}
	bit := uint64(1) << (diff % 64)
	if *word&bit != 0 {
		return nil
	}
	*word |= bit
	return plain
}
