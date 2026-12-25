package ipsec

import (
	"bytes"
	"encoding/binary"
	"maps"
	"math/rand/v2"
	"net/netip"
	"testing"
	"time"
)

// fakeKernel remembers the installed keys.
type fakeKernel struct {
	in, out map[uint32]string
	using   uint32
}

func newFakeKernel() *fakeKernel {
	return &fakeKernel{in: map[uint32]string{}, out: map[uint32]string{}}
}

func (k *fakeKernel) add(s *session) error {
	k.in[s.in], k.out[s.out] = string(s.inKey), string(s.outKey)
	return nil
}
func (k *fakeKernel) use(s *session) error { k.using = s.out; return nil }
func (k *fakeKernel) drop(s *session)      { delete(k.in, s.in); delete(k.out, s.out) }

type end struct {
	*exchange
	k     *fakeKernel
	inbox [][]byte
}

// wire joins two ends; lose decides which messages vanish.
type wire struct {
	t    *testing.T
	a, b *end
	now  time.Time
	lose func(n int) bool
	n    int
}

func (w *wire) start(client bool, secret byte) *end {
	e := &end{k: newFakeKernel()}
	e.exchange = &exchange{cfg: Config{
		Local: netip.MustParseAddr("192.0.2.1"), Peer: netip.MustParseAddr("192.0.2.2"),
		Key: 7, Client: client, Secret: bytes.Repeat([]byte{secret}, SecretSize),
	}, kernel: e.k}
	e.write = func(b []byte) {
		w.n++
		if w.lose != nil && w.lose(w.n) {
			return
		}
		other := w.b
		if !client {
			other = w.a
		}
		if other != nil {
			other.inbox = append(other.inbox, bytes.Clone(b))
		}
	}
	return e
}

func newWire(t *testing.T) *wire {
	w := &wire{t: t, now: time.Unix(1e9, 0)}
	w.a, w.b = w.start(true, 1), w.start(false, 1)
	return w
}

func (w *wire) run(d time.Duration) {
	w.t.Helper()
	for until := w.now.Add(d); w.now.Before(until); w.now = w.now.Add(tick) {
		for _, e := range []*end{w.a, w.b} {
			if err := e.advance(w.now); err != nil {
				w.t.Fatal(err)
			}
		}
		for len(w.a.inbox)+len(w.b.inbox) > 0 {
			for _, e := range []*end{w.a, w.b} {
				in := e.inbox
				e.inbox = nil
				for _, m := range in {
					if err := e.receive(m, w.now); err != nil {
						w.t.Fatal(err)
					}
				}
			}
		}
	}
}

// joined checks that each end sends with a key the other one receives with.
func (w *wire) joined() bool {
	ab, ba := w.a.k.using, w.b.k.using
	return ab != 0 && ba != 0 && w.a.k.out[ab] != "" && w.a.k.out[ab] == w.b.k.in[ab] && w.b.k.out[ba] != "" && w.b.k.out[ba] == w.a.k.in[ba]
}

func TestValidateConfig(t *testing.T) {
	good := Config{Local: netip.MustParseAddr("192.0.2.1"), Peer: netip.MustParseAddr("192.0.2.2"), Key: 7, Secret: bytes.Repeat([]byte{1}, SecretSize)}
	if err := good.validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Config){
		"short secret": func(c *Config) { c.Secret = c.Secret[:8] },
		"no key":       func(c *Config) { c.Key = 0 },
		"mixed family": func(c *Config) { c.Peer = netip.MustParseAddr("fd00::1") },
		"no address":   func(c *Config) { c.Local = netip.Addr{} },
	} {
		bad := good
		bad.Secret = bytes.Clone(good.Secret)
		change(&bad)
		if bad.validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestExchange(t *testing.T) {
	w := newWire(t)
	w.run(tick)
	if !w.joined() {
		t.Fatal("no common keys after one round")
	}
	if key := w.a.k.out[w.a.k.using]; len(key) != espKeySize || key == w.b.k.out[w.b.k.using] {
		t.Fatal("both directions share a key")
	}
}

func TestExchangeOverLossyPath(t *testing.T) {
	for seed := range uint64(20) {
		w := newWire(t)
		rnd := rand.New(rand.NewPCG(seed, 1))
		w.lose = func(int) bool { return rnd.IntN(10) < 6 }
		w.run(time.Minute)
		if !w.joined() {
			t.Fatalf("no keys with 60%% loss (seed %d)", seed)
		}
	}
}

func TestRekeyingNeverInterrupts(t *testing.T) {
	w := newWire(t)
	w.run(time.Second)
	first := w.a.k.using
	seen := maps.Clone(w.a.k.out)
	for range 4 * 3600 * 3 {
		w.run(tick)
		if !w.joined() {
			t.Fatal("the ends lost each other while changing keys")
		}
		for spi, key := range w.a.k.out {
			if old, ok := seen[spi]; ok && old != key {
				t.Fatal("a number was reused")
			}
			seen[spi] = key
		}
	}
	if len(seen) < 3 || w.a.k.using == first {
		t.Fatalf("%d sets of keys in three hours", len(seen))
	}
	w.run(2 * retireTime)
	if len(w.a.k.in) != 1 || len(w.b.k.in) != 1 {
		t.Fatalf("old keys stay: %d and %d", len(w.a.k.in), len(w.b.k.in))
	}
}

func TestEitherEndRestarts(t *testing.T) {
	w := newWire(t)
	w.run(time.Second)
	w.a = w.start(true, 1)
	w.run(time.Second)
	if !w.joined() {
		t.Fatal("not back after the client restarted")
	}
	w.b = w.start(false, 1)
	w.run(pingEvery + time.Second)
	if !w.joined() {
		t.Fatal("not back after the server restarted")
	}
}

func TestStrangersAreIgnored(t *testing.T) {
	w := newWire(t)
	w.b = w.start(false, 2)
	w.run(10 * time.Second)
	if len(w.b.k.in) != 0 || w.a.k.using != 0 {
		t.Fatal("keys despite different secrets")
	}

	// A forged notice costs one exchange at most and never the present keys.
	w = newWire(t)
	w.run(10 * time.Second)
	forged := append(message(msgUnknown), binary.BigEndian.AppendUint32(nil, w.a.cur.out)...)
	for range 100 {
		if err := w.a.receive(forged, w.now); err != nil {
			t.Fatal(err)
		}
		if !w.joined() {
			t.Fatal("a forged notice broke the link")
		}
	}

	w = newWire(t)
	var taped [][]byte
	write := w.a.write
	w.a.write = func(b []byte) { taped = append(taped, bytes.Clone(b)); write(b) }
	w.run(5 * time.Second)
	used := w.b.k.using
	for _, m := range append(taped, nil, make([]byte, 4), make([]byte, 5), make([]byte, 40)) {
		for i := range len(m) {
			bad := bytes.Clone(m)
			bad[i] ^= 1
			if err := w.b.receive(bad, w.now); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.b.receive(m, w.now); err != nil {
			t.Fatal(err)
		}
	}
	if w.b.k.using != used || !w.joined() {
		t.Fatal("replayed or damaged messages changed the keys")
	}
	w.run(rekeyAfter)
	w.run(20 * time.Second)
	if !w.joined() || w.b.k.using == used {
		t.Fatal("no new keys after a replay")
	}
	w.a.close()
	w.b.close()
	if len(w.a.k.in)+len(w.b.k.in)+len(w.a.k.out)+len(w.b.k.out) != 0 {
		t.Fatal("keys stay after closing")
	}
}
