package cover

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"marmot/internal/transport"
)

func TestChameleonSkins(t *testing.T) {
	for _, s := range skins {
		if got, ok := matchSkin(s.path, s.contentType); !ok || got != s {
			t.Errorf("matchSkin(%q,%q) did not return its own skin", s.path, s.contentType)
		}
	}
	if _, ok := matchSkin("/v1/logs", "text/plain"); ok {
		t.Error("a wrong content type must not match")
	}
	if _, ok := matchSkin("/nope", "application/json"); ok {
		t.Error("an unknown path must not match")
	}
	seen := map[string]bool{}
	for range 300 {
		seen[pickSkin().userAgent] = true
	}
	if len(seen) < 3 {
		t.Errorf("pickSkin only produced %d distinct disguises in 300 draws", len(seen))
	}
}

func TestChameleonRoundtrip(t *testing.T) {
	l, err := Transport{}.Listen(context.Background(), transport.ListenConfig{
		Addr:    netip.MustParseAddrPort("127.0.0.1:0"),
		Options: map[string]any{"chameleon": true, "decoy": "nginx", "decoy_seed": "cham-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })

	// A probe to a path no skin uses still gets the nginx decoy.
	resp, err := http.Get("http://" + l.Addr().String() + "/definitely-not-a-skin")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || !strings.HasPrefix(resp.Header.Get("Server"), "nginx") {
		t.Fatalf("decoy: status=%d server=%q", resp.StatusCode, resp.Header.Get("Server"))
	}

	// Dial several times so different skins are exercised; each must round-trip.
	for i := range 8 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		c, err := Transport{}.Dial(ctx, transport.Endpoint{
			Addr:    netip.MustParseAddrPort(l.Addr().String()),
			Options: map[string]any{"chameleon": true},
		}, netip.Addr{})
		if err != nil {
			cancel()
			t.Fatalf("dial %d: %v", i, err)
		}
		s, err := l.Accept()
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		msg := bytes.Repeat([]byte{byte(i), 0x5A, 0xA5}, 200)
		errCh := make(chan error, 1)
		go func() { _, e := c.Write(msg); errCh <- e }()
		got := make([]byte, len(msg))
		if _, err := io.ReadFull(s, got); err != nil || !bytes.Equal(got, msg) {
			t.Fatalf("dial %d: server read err=%v equal=%v", i, err, bytes.Equal(got, msg))
		}
		if err := <-errCh; err != nil {
			t.Fatalf("dial %d: client write: %v", i, err)
		}
		_ = c.Close()
		_ = s.Close()
		cancel()
	}
}
