package tls

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"marmot/internal/transport"
)

type recordWriter struct {
	net.Conn
	mu     sync.Mutex
	writes [][]byte
}

func (r *recordWriter) Write(p []byte) (int, error) {
	r.mu.Lock()
	r.writes = append(r.writes, append([]byte(nil), p...))
	r.mu.Unlock()
	return r.Conn.Write(p)
}

func TestFragConnSplitsFirstWriteOnly(t *testing.T) {
	a, b := net.Pipe()
	defer func() { _ = a.Close(); _ = b.Close() }()

	rec := &recordWriter{Conn: a}
	wrapped, err := wrapFrag(rec, map[string]any{"frag_bytes": int64(16)})
	if err != nil {
		t.Fatal(err)
	}

	go func() {
		buf := make([]byte, 128)
		_, _ = io.ReadFull(b, buf[:50])
		_, _ = io.ReadFull(b, buf[:40])
	}()

	first := bytes.Repeat([]byte("A"), 50)
	if n, err := wrapped.Write(first); err != nil || n != 50 {
		t.Fatalf("first write: n=%d err=%v", n, err)
	}
	second := bytes.Repeat([]byte("B"), 40)
	if n, err := wrapped.Write(second); err != nil || n != 40 {
		t.Fatalf("second write: n=%d err=%v", n, err)
	}

	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.writes) != 5 {
		t.Fatalf("expected 4 chunks + 1 full write = 5, got %d", len(rec.writes))
	}
	for i, w := range rec.writes[:4] {
		if len(w) > 16 {
			t.Fatalf("chunk %d length %d > 16", i, len(w))
		}
	}
	if len(rec.writes[4]) != 40 {
		t.Fatalf("second write was fragmented: len=%d", len(rec.writes[4]))
	}
}

func TestFragValidation(t *testing.T) {
	a, b := net.Pipe()
	defer func() { _ = a.Close(); _ = b.Close() }()

	if _, err := wrapFrag(a, map[string]any{"frag_bytes": int64(1000)}); err == nil {
		t.Fatal("expected error for frag_bytes > 512")
	}
	if _, err := wrapFrag(a, map[string]any{"frag_bytes": int64(32), "frag_delay": "-1ms"}); err == nil {
		t.Fatal("expected error for negative frag_delay")
	}
}

func TestTLSHandshakeWithFragmentation(t *testing.T) {
	l, err := Transport{}.Listen(context.Background(), transport.ListenConfig{
		Addr: netip.MustParseAddrPort("127.0.0.1:0"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })

	type acceptRes struct {
		conn transport.Conn
		err  error
	}
	accepted := make(chan acceptRes, 1)
	go func() {
		s, err := l.Accept()
		if err != nil {
			accepted <- acceptRes{nil, err}
			return
		}
		buf := make([]byte, 4)
		_, err = io.ReadFull(s, buf)
		if err == nil && string(buf) != "ping" {
			err = io.ErrUnexpectedEOF
		}
		accepted <- acceptRes{s, err}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c, err := Transport{}.Dial(ctx, transport.Endpoint{
		Addr:    netip.MustParseAddrPort(l.Addr().String()),
		Options: map[string]any{"sni": "example.com", "frag_bytes": int64(24), "frag_delay": "1ms", "frag_sni": true},
	}, netip.Addr{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if _, err := c.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	res := <-accepted
	if res.conn != nil {
		t.Cleanup(func() { _ = res.conn.Close() })
	}
	if res.err != nil {
		t.Fatalf("server: %v", res.err)
	}
}

func TestSplitHelloHidesTheName(t *testing.T) {
	const sni = "secret.example.com"
	body := append(bytes.Repeat([]byte{1}, 100), sni+"tail"...)
	hello := append([]byte{22, 3, 1, 0, byte(len(body))}, body...)
	parts := splitHello(hello, sni)
	if len(parts) != 2 {
		t.Fatalf("%d parts", len(parts))
	}
	var joined []byte
	for _, p := range parts {
		if bytes.Contains(p, []byte(sni)) || p[0] != 22 || int(p[3])<<8|int(p[4]) != len(p)-5 {
			t.Fatalf("bad record %x", p)
		}
		joined = append(joined, p[5:]...)
	}
	if !bytes.Equal(joined, body) {
		t.Fatal("the message changed")
	}
	for _, p := range [][]byte{nil, hello[:20], body} {
		if got := splitHello(p, sni); len(got) != 1 {
			t.Fatalf("split %x", p)
		}
	}
}
