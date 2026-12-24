package crypto

import (
	"bytes"
	"crypto/ed25519"
	"net"
	"testing"
)

func pair(t testing.TB) (a, b CipherPair) {
	t.Helper()
	idA, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	idB, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	x, err := X25519PublicFromEd25519(idA.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	r := NewResponder(idB, func(k []byte) (ed25519.PublicKey, bool) { return idA.PublicKey(), bytes.Equal(k, x) })
	ca, cb := net.Pipe()
	done := make(chan error, 1)
	go func() {
		acc, err := r.Respond(cb, func(_ ed25519.PublicKey, h Hello) Welcome {
			if h.Caps != CapUDP {
				t.Errorf("the session sees caps %b", h.Caps)
			}
			return Welcome{Status: StatusOK, Caps: h.Caps}
		})
		b = acc.Ciphers
		if err != nil {
			_ = cb.Close() // or the initiator waits for ever
		}
		done <- err
	}()
	a, w, err := Initiate(ca, idA, idB.PublicKey(), Hello{Caps: CapUDP, NodeID: "a"})
	if err != nil {
		t.Fatal(err, <-done)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if w.Caps != CapUDP {
		t.Fatalf("the session sees caps %b", w.Caps)
	}
	return a, b
}

// Both ciphers carry records in and out of order, and refuse changed ones.
func TestRecordCiphers(t *testing.T) {
	had := hasAES
	defer func() { hasAES = had }()
	for _, aes := range []bool{false, true} {
		hasAES = aes
		a, b := pair(t)
		if (a.Send.chacha == nil) != aes || (b.Recv.chacha == nil) != aes {
			t.Fatalf("aes=%v: wrong cipher", aes)
		}
		msg := []byte("a record")
		for range 3 {
			ct, err := a.Send.Seal(nil, msg)
			if err != nil {
				t.Fatal(err)
			}
			bad := bytes.Clone(ct)
			bad[0] ^= 1
			if _, err := b.Recv.Open(nil, bad); err == nil {
				t.Fatal("a changed record was opened")
			}
			if pt, err := b.Recv.Open(nil, ct); err != nil || !bytes.Equal(pt, msg) {
				t.Fatalf("aes=%v: %q, %v", aes, pt, err)
			}
		}
		// Around a change of keys, late records still open.
		seq := []uint64{aesEpoch - 2, aesEpoch, aesEpoch - 1, aesEpoch + 1, 3 * aesEpoch}
		var sealed [][]byte
		for _, n := range []uint64{aesEpoch - 2, aesEpoch - 1, aesEpoch, aesEpoch + 1, 3 * aesEpoch} {
			sealed = append(sealed, b.Send.SealAt(nil, n, msg))
		}
		for i, j := range []int{0, 2, 1, 3, 4} {
			if pt, err := a.Recv.OpenAt(nil, seq[i], sealed[j]); err != nil || !bytes.Equal(pt, msg) {
				t.Fatalf("aes=%v record %d: %v", aes, seq[i], err)
			}
		}
	}
}

func BenchmarkSeal(b *testing.B) {
	had := hasAES
	defer func() { hasAES = had }()
	for _, tc := range []struct {
		name string
		aes  bool
	}{{"chacha", false}, {"aes", true}} {
		b.Run(tc.name, func(b *testing.B) {
			hasAES = tc.aes
			p, _ := pair(b)
			buf := make([]byte, 16<<10, 17<<10)
			b.SetBytes(int64(len(buf)))
			for b.Loop() {
				if _, err := p.Send.Seal(buf[:0], buf); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
