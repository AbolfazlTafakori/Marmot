package tcp

import (
	"bytes"
	"context"
	"io"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/transport"
)

func TestMaskedTCPRoundtrip(t *testing.T)    { testMasked(t, false) }
func TestMaskedTCPAsTLSRecords(t *testing.T) { testMasked(t, true) }

func testMasked(t *testing.T, record bool) {
	opts := map[string]any{"mask": "stealth-plus-secret", "tls_record": record}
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

	s, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	msg := bytes.Repeat([]byte("marmot-stealth+"), 128)
	done := make(chan error, 1)
	go func() {
		if _, err := c.Write(msg); err != nil {
			done <- err
			return
		}
		reply := make([]byte, 5)
		if _, err := io.ReadFull(c, reply); err != nil || string(reply) != "world" {
			done <- io.ErrUnexpectedEOF
			return
		}
		done <- nil
	}()

	got := make([]byte, len(msg))
	if _, err := io.ReadFull(s, got); err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("server read mismatch: err=%v", err)
	}
	if _, err := s.Write([]byte("world")); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
