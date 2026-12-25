package udp

import (
	"bytes"
	"context"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/transport"
)

func TestMaskerRoundtrip(t *testing.T) {
	m, err := newMasker("test-secret", 32)
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{1, 15, 64, m.maxPayload()} {
		payload := bytes.Repeat([]byte{0xAB}, size)
		var buf1, buf2, plain [maxDatagram]byte

		pkt1, err := m.seal(buf1[:0], payload, nil)
		if err != nil {
			t.Fatalf("seal(%d): %v", size, err)
		}
		pkt2, err := m.seal(buf2[:0], payload, nil)
		if err != nil {
			t.Fatalf("seal2(%d): %v", size, err)
		}
		if len(pkt1) > maxDatagram {
			t.Fatalf("sealed len %d > %d", len(pkt1), maxDatagram)
		}
		if size < minSmallPad && len(pkt1) < maskHeaderLen+minSmallPad {
			t.Fatalf("small payload not padded: len=%d", len(pkt1))
		}
		if bytes.Equal(pkt1[:maskSaltSize], pkt2[:maskSaltSize]) {
			t.Fatal("salt reused across packets")
		}

		got, ok := m.open(plain[:0], pkt1)
		if !ok || !bytes.Equal(got, payload) {
			t.Fatalf("open(%d): ok=%v len=%d", size, ok, len(got))
		}
	}

	// Wrong key or truncated packet must not recover the payload.
	other, _ := newMasker("other-secret", 32)
	var sbuf, obuf [maxDatagram]byte
	orig := []byte{kindHandshake, 0, 1, 2, 3}
	pkt, _ := m.seal(sbuf[:0], orig, nil)
	if got, ok := other.open(obuf[:0], pkt); ok && bytes.Equal(got, orig) {
		t.Fatal("wrong key recovered original payload")
	}
	if _, ok := m.open(obuf[:0], pkt[:maskHeaderLen]); ok {
		t.Fatal("truncated packet should fail")
	}
}

func TestMaskerOptionsValidation(t *testing.T) {
	if m, err := maskerFromOptions(nil); err != nil || m != nil {
		t.Fatalf("empty options: m=%v err=%v", m, err)
	}
	if _, err := maskerFromOptions(map[string]any{"mask": "s", "pad_max": int64(300)}); err == nil {
		t.Fatal("expected error for pad_max > 255")
	}
}

func TestMaskedTransportEndToEnd(t *testing.T) {
	opts := map[string]any{"mask": "shared-tunnel-secret", "pad_max": int64(24)}
	l, err := Transport{}.Listen(context.Background(), transport.ListenConfig{
		Addr:    netip.MustParseAddrPort("127.0.0.1:0"),
		Options: opts,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Transport{}.Dial(ctx, transport.Endpoint{
		Addr:    netip.MustParseAddrPort(l.Addr().String()),
		Options: opts,
	}, netip.Addr{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })

	if _, err := c.Write([]byte("hello-noise-1")); err != nil {
		t.Fatal(err)
	}
	s, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	hsBuf := make([]byte, 64)
	n, err := s.Read(hsBuf)
	if err != nil || string(hsBuf[:n]) != "hello-noise-1" {
		t.Fatalf("server read: n=%d err=%v", n, err)
	}
	if _, err := s.Write([]byte("welcome-noise-2")); err != nil {
		t.Fatal(err)
	}
	n, err = c.Read(hsBuf)
	if err != nil || string(hsBuf[:n]) != "welcome-noise-2" {
		t.Fatalf("client read: n=%d err=%v", n, err)
	}

	cd := c.(transport.Datagrammer)
	sd := s.(transport.Datagrammer)
	if cd.MaxDatagramSize() >= maxDatagram-1 {
		t.Fatalf("MaxDatagramSize did not shrink for mask overhead: %d", cd.MaxDatagramSize())
	}
	msg := bytes.Repeat([]byte{0x55}, cd.MaxDatagramSize())
	if err := cd.SendDatagram(msg); err != nil {
		t.Fatal(err)
	}
	got, err := sd.ReceiveDatagram(ctx)
	if err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("ReceiveDatagram: err=%v len=%d", err, len(got))
	}
}

func BenchmarkMaskSealOpen(b *testing.B) {
	m, _ := newMasker("bench-secret", 32)
	payload := bytes.Repeat([]byte{0x42}, 1000)
	var sealed, plain [maxDatagram]byte
	b.ReportAllocs()
	for b.Loop() {
		pkt, err := m.seal(sealed[:0], payload, nil)
		if err != nil {
			b.Fatal(err)
		}
		if _, ok := m.open(plain[:0], pkt); !ok {
			b.Fatal("open failed")
		}
	}
}

func TestLooks(t *testing.T) {
	for _, name := range Looks() {
		m, err := maskerFromOptions(map[string]any{"mask": "secret", "look": name})
		if err != nil {
			t.Fatal(err)
		}
		if m.head > maxLook {
			t.Fatalf("%s: header of %d", name, m.head)
		}
		st := newLookState()
		for n := 1; n <= m.maxPayload(); n += 13 {
			in := bytes.Repeat([]byte{7}, n)
			pkt, err := m.seal(nil, in, st)
			if err != nil {
				t.Fatalf("%s: %d bytes: %v", name, n, err)
			}
			if len(pkt) > maxDatagram || m.look.align > 0 && len(pkt)%m.look.align != 0 {
				t.Fatalf("%s: datagram of %d", name, len(pkt))
			}
			if out, ok := m.open(nil, pkt); !ok || !bytes.Equal(out, in) {
				t.Fatalf("%s: %d bytes did not come back", name, n)
			}
		}
		// A datagram whose first byte the look does not accept is rejected by
		// the look's cheap filter. (Deeper rejection is the session's job: the
		// mask is unauthenticated obfuscation, so a header-less datagram that
		// slips past the filter is only caught there, not here.)
		plain, _ := maskerFromOptions(map[string]any{"mask": "secret"})
		bare, _ := plain.seal(nil, []byte("x"), nil)
		reject := byte(0xFF)
		for b := 0; b < 256; b++ {
			if !m.look.first(byte(b)) {
				reject = byte(b)
				break
			}
		}
		mangled := append([]byte(nil), bare...)
		mangled[0] = reject
		if _, ok := m.open(nil, mangled); ok {
			t.Fatalf("%s: accepted a datagram whose header byte %#x the look rejects", name, reject)
		}
	}
	for _, bad := range []map[string]any{{"look": "srtp"}, {"mask": "s", "look": "fax"}} {
		if _, err := maskerFromOptions(bad); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}
