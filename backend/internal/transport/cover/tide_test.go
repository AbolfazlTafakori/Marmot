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

func TestTideRoundtrip(t *testing.T) {
	l, err := TideTransport{}.Listen(context.Background(), transport.ListenConfig{
		Addr:    netip.MustParseAddrPort("127.0.0.1:0"),
		Options: map[string]any{"decoy": "nginx", "decoy_seed": "tide-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })

	// An unrelated probe gets the nginx decoy, not a tunnel.
	resp, err := http.Get("http://" + l.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || !strings.HasPrefix(resp.Header.Get("Server"), "nginx") {
		t.Fatalf("decoy: status=%d", resp.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := TideTransport{}.Dial(ctx, transport.Endpoint{Addr: netip.MustParseAddrPort(l.Addr().String())}, netip.Addr{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	s, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	up := bytes.Repeat([]byte{1, 2, 3, 0xff, 0}, 500)
	down := bytes.Repeat([]byte{9, 8, 7}, 700)
	errCh := make(chan error, 1)
	go func() {
		if _, e := c.Write(up); e != nil {
			errCh <- e
			return
		}
		got := make([]byte, len(down))
		_, e := io.ReadFull(c, got)
		if e == nil && !bytes.Equal(got, down) {
			e = io.ErrUnexpectedEOF
		}
		errCh <- e
	}()
	got := make([]byte, len(up))
	if _, e := io.ReadFull(s, got); e != nil || !bytes.Equal(got, up) {
		t.Fatalf("server read upload: %v", e)
	}
	if _, e := s.Write(down); e != nil {
		t.Fatal(e)
	}
	if e := <-errCh; e != nil {
		t.Fatal(e)
	}
}
