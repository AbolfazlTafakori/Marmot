// Package ipsec protects the GRE packets of one link with the kernel's ESP.
// Both ends share a secret. A small key exchange over UDP turns it into
// fresh keys when a link starts, every hour, and when either end restarts,
// so that no key is used twice and an old one tells nothing about traffic
// recorded later (ADR-0029).
package ipsec

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"net/netip"
	"time"

	"github.com/flynn/noise"
)

// SecretSize is the length of the secret both ends share.
const SecretSize = 32

// Config describes one protected link.
type Config struct {
	Local, Peer netip.Addr
	// Port is the UDP port of the key exchange on both ends. With UDP the
	// ESP packets use it as well, as through a NAT.
	Port   int
	UDP    bool
	Key    uint32 // the GRE key of the protected packets
	Secret []byte
	Client bool // starts the exchange
}

const (
	tick       = 250 * time.Millisecond
	resend     = time.Second
	giveUp     = 5 * time.Second // of an exchange, before one with new keys
	pingEvery  = 2 * time.Second
	silence    = 6 * time.Second  // the peer has lost our keys
	retireTime = 10 * time.Second // packets under the old keys may be on the way
	espKeySize = 36               // AES-256 and the salt of RFC 4106
	headerSize = 13
)

// rekeyAfter is how long one set of keys is used.
var rekeyAfter = time.Hour

// Message types. A message starts with four zero bytes, which no ESP packet
// does, then its type.
const (
	msgInit = iota + 1
	msgReply
	msgControl
	// msgUnknown answers a control message for keys the server does not have.
	// Nothing proves who sent it, so it only makes the client negotiate early,
	// which leaves the present keys in use.
	msgUnknown
)

// What a control message says.
const (
	confirm = iota + 1
	confirmed
	ping
	pong
)

// kernel holds the keys and says which of them outgoing packets use.
type kernel interface {
	add(s *session) error
	use(s *session) error
	drop(s *session)
}

// session is one set of keys.
type session struct {
	in, out       uint32 // SPIs
	inKey, outKey []byte // ESP keys, cleared once installed
	send, recv    cipher.AEAD
	sent, high    uint64
	born          time.Time
	settled       bool // the peer is known to use it
}

type retired struct {
	s     *session
	until time.Time
}

type attempt struct {
	hs          *noise.HandshakeState
	msg         []byte
	in          uint32
	began, sent time.Time
}

// exchange is the state of one end. It is driven by one goroutine through
// receive and advance.
type exchange struct {
	cfg    Config
	kernel kernel
	write  func([]byte)

	cur     *session
	old     []retired
	heard   time.Time
	pinged  time.Time
	attempt *attempt // client

	next             *session // server: installed, not confirmed yet
	lastInit, answer []byte   // server: a repeated request gets the same answer
}

var suite = noise.NewCipherSuite(noise.DH25519, noise.CipherAESGCM, noise.HashSHA256)

func (x *exchange) handshake(initiator bool) (*noise.HandshakeState, error) {
	return noise.NewHandshakeState(noise.Config{
		CipherSuite: suite, Pattern: noise.HandshakeNN, Initiator: initiator,
		Prologue:     binary.BigEndian.AppendUint32([]byte("marmot ipsec 1"), x.cfg.Key),
		PresharedKey: x.cfg.Secret,
	})
}

func newSPI() uint32 {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return binary.BigEndian.Uint32(b[:]) | 1<<16 // below 256 is reserved
}

func newSession(in, out uint32, send, recv *noise.CipherState, now time.Time) (*session, error) {
	s := &session{in: in, out: out, born: now}
	derive := func(cs *noise.CipherState) ([]byte, cipher.AEAD, error) {
		root := cs.UnsafeKey()
		defer clear(root[:])
		esp, err := hkdf.Expand(sha256.New, root[:], "esp", espKeySize)
		if err != nil {
			return nil, nil, err
		}
		control, err := hkdf.Expand(sha256.New, root[:], "control", 32)
		if err != nil {
			return nil, nil, err
		}
		block, err := aes.NewCipher(control)
		if err != nil {
			return nil, nil, err
		}
		aead, err := cipher.NewGCM(block)
		return esp, aead, err
	}
	var err error
	if s.outKey, s.send, err = derive(send); err != nil {
		return nil, err
	}
	s.inKey, s.recv, err = derive(recv)
	return s, err
}

func message(kind byte) []byte { return []byte{0, 0, 0, 0, kind} }

// receive handles one message. It returns an error only if the kernel
// refuses the keys; anything else that is wrong with a message is ignored.
func (x *exchange) receive(b []byte, now time.Time) error {
	if len(b) < 5 || [4]byte(b[:4]) != [4]byte{} {
		return nil
	}
	body := b[5:]
	switch {
	case b[4] == msgInit && !x.cfg.Client:
		return x.reply(body, now)
	case b[4] == msgReply && x.cfg.Client:
		return x.finish(body, now)
	case b[4] == msgControl:
		return x.control(body, now)
	case b[4] == msgUnknown && x.cfg.Client:
		if x.attempt == nil && x.cur != nil && now.Sub(x.cur.born) > pingEvery && bytes.Equal(body, binary.BigEndian.AppendUint32(nil, x.cur.out)) {
			return x.begin(now)
		}
	}
	return nil
}

func (x *exchange) reply(body []byte, now time.Time) error {
	if x.answer != nil && bytes.Equal(body, x.lastInit) {
		x.write(x.answer)
		return nil
	}
	hs, err := x.handshake(false)
	if err != nil {
		return err
	}
	theirs, _, _, err := hs.ReadMessage(nil, body)
	if err != nil || len(theirs) != 4 {
		return nil
	}
	in := newSPI()
	answer, recv, send, err := hs.WriteMessage(message(msgReply), binary.BigEndian.AppendUint32(nil, in))
	if err != nil {
		return err
	}
	s, err := newSession(in, binary.BigEndian.Uint32(theirs), send, recv, now)
	if err != nil {
		return err
	}
	// The peer sends with these keys as soon as it has the answer.
	if err := x.kernel.add(s); err != nil {
		return err
	}
	if x.next != nil {
		x.kernel.drop(x.next)
	}
	x.next, x.lastInit, x.answer = s, bytes.Clone(body), answer
	x.write(answer)
	return nil
}

func (x *exchange) finish(body []byte, now time.Time) error {
	a := x.attempt
	if a == nil {
		return nil
	}
	theirs, send, recv, err := a.hs.ReadMessage(nil, body)
	if err != nil || len(theirs) != 4 || send == nil {
		return nil // forged, or an answer to an earlier request
	}
	x.attempt = nil
	s, err := newSession(a.in, binary.BigEndian.Uint32(theirs), send, recv, now)
	if err != nil {
		return err
	}
	if err := x.kernel.add(s); err != nil {
		return err
	}
	x.heard = now
	if err := x.adopt(s, now); err != nil {
		return err
	}
	x.say(s, confirm)
	return nil
}

// adopt sends with s from now on and keeps receiving with the old keys for
// a moment.
func (x *exchange) adopt(s *session, now time.Time) error {
	if err := x.kernel.use(s); err != nil {
		return err
	}
	if x.cur != nil {
		x.old = append(x.old, retired{x.cur, now.Add(retireTime)})
	}
	x.cur = s
	return nil
}

func (x *exchange) say(s *session, what byte) {
	s.sent++
	b := binary.BigEndian.AppendUint32(message(msgControl), s.out)
	b = binary.BigEndian.AppendUint64(b, s.sent)
	x.write(s.send.Seal(b, nonce(s.sent), []byte{what}, b[4:]))
}

func nonce(n uint64) []byte { return binary.BigEndian.AppendUint64(make([]byte, 4, 12), n) }

func (x *exchange) control(body []byte, now time.Time) error {
	if len(body) < headerSize-1 {
		return nil
	}
	spi, n := binary.BigEndian.Uint32(body), binary.BigEndian.Uint64(body[4:])
	s := x.cur
	if x.next != nil && x.next.in == spi {
		s = x.next
	}
	if s == nil && !x.cfg.Client {
		x.write(append(message(msgUnknown), body[:4]...))
	}
	if s == nil || s.in != spi || n <= s.high {
		return nil
	}
	aad := append([]byte{msgControl}, body[:12]...)
	what, err := s.recv.Open(nil, nonce(n), body[12:], aad)
	if err != nil || len(what) != 1 {
		return nil
	}
	s.high, x.heard = n, now
	switch what[0] {
	case confirm:
		if s == x.next {
			x.next = nil
			if err := x.adopt(s, now); err != nil {
				return err
			}
			s.settled = true
		}
		x.say(s, confirmed)
	case confirmed:
		s.settled = true
	case ping:
		x.say(s, pong)
	}
	return nil
}

// advance does what is due: it repeats what was not answered, starts new
// keys and forgets old ones.
func (x *exchange) advance(now time.Time) error {
	for len(x.old) > 0 && now.After(x.old[0].until) {
		x.kernel.drop(x.old[0].s)
		x.old = x.old[1:]
	}
	if !x.cfg.Client {
		return nil
	}
	if a := x.attempt; a != nil {
		if now.Sub(a.began) > giveUp {
			x.attempt = nil
		} else if now.Sub(a.sent) >= resend {
			a.sent = now
			x.write(a.msg)
		}
	}
	if x.attempt == nil && (x.cur == nil || now.Sub(x.heard) > silence || now.Sub(x.cur.born) > rekeyAfter) {
		if err := x.begin(now); err != nil {
			return err
		}
	}
	if x.cur == nil {
		return nil
	}
	if !x.cur.settled {
		x.say(x.cur, confirm)
	} else if now.Sub(x.pinged) >= pingEvery {
		x.pinged = now
		x.say(x.cur, ping)
	}
	return nil
}

func (x *exchange) begin(now time.Time) error {
	hs, err := x.handshake(true)
	if err != nil {
		return err
	}
	in := newSPI()
	msg, _, _, err := hs.WriteMessage(message(msgInit), binary.BigEndian.AppendUint32(nil, in))
	if err != nil {
		return err
	}
	x.attempt = &attempt{hs: hs, msg: msg, in: in, began: now, sent: now}
	x.write(msg)
	return nil
}

// close forgets every key.
func (x *exchange) close() {
	for _, r := range x.old {
		x.kernel.drop(r.s)
	}
	for _, s := range []*session{x.cur, x.next} {
		if s != nil {
			x.kernel.drop(s)
		}
	}
	x.old, x.cur, x.next = nil, nil, nil
}

func (c Config) validate() error {
	if len(c.Secret) != SecretSize {
		return errors.New("ipsec: the secret must have 32 bytes")
	}
	if !c.Local.IsValid() || !c.Peer.IsValid() || c.Local.BitLen() != c.Peer.BitLen() || c.Key == 0 {
		return errors.New("ipsec: need two addresses of one family and a GRE key")
	}
	return nil
}
