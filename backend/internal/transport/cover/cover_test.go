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

func TestCoverRoundtripAndDecoy(t *testing.T) {
	l, err := Transport{}.Listen(context.Background(), transport.ListenConfig{
		Addr:    netip.MustParseAddrPort("127.0.0.1:0"),
		Options: map[string]any{"path": "/v1/telemetry", "decoy": "nginx", "decoy_seed": "cover-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })

	// Active probe GET -> nginx 404 decoy
	resp, err := http.Get("http://" + l.Addr().String() + "/v1/telemetry")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || !strings.HasPrefix(resp.Header.Get("Server"), "nginx") {
		t.Fatalf("decoy probe: status=%d server=%q", resp.StatusCode, resp.Header.Get("Server"))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c, err := Transport{}.Dial(ctx, transport.Endpoint{
		Addr:    netip.MustParseAddrPort(l.Addr().String()),
		Options: map[string]any{"path": "/v1/telemetry"},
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

	msg := bytes.Repeat([]byte{0xDE, 0xAD, 0xBE, 0xEF, 0x01}, 400)
	errCh := make(chan error, 1)
	go func() {
		if _, err := c.Write(msg); err != nil {
			errCh <- err
			return
		}
		reply := make([]byte, 7)
		if _, err := io.ReadFull(c, reply); err != nil || string(reply) != "ack-ok!" {
			errCh <- io.ErrUnexpectedEOF
			return
		}
		errCh <- nil
	}()

	got := make([]byte, len(msg))
	if _, err := io.ReadFull(s, got); err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("server read: err=%v", err)
	}
	if _, err := s.Write([]byte("ack-ok!")); err != nil {
		t.Fatal(err)
	}
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
}
