package session

import (
	"bytes"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) failovers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Count(b.buf.String(), "msg=failover")
}

// With no standby left, the stream moves to the next path that joins. That
// is a failover as much as the promotion of a standby is, and is reported
// once. The first path of a session is not one.
func TestFailoverToAJoiningPathIsReported(t *testing.T) {
	logs := &lockedBuffer{}
	cfg := testConnConfig(Initiator)
	cfg.Logger = slog.New(slog.NewTextHandler(logs, nil))
	a, err := NewResumableConn(cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewResumableConn(testConnConfig(Responder))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(); _ = b.Close() })
	join := func() *faultConn {
		fa, fb, raw := framePair(t)
		if _, err := b.AddPath(fb, PathMeta{Transport: "test"}); err != nil {
			t.Fatal(err)
		}
		if _, err := a.AddPath(fa, PathMeta{Transport: "test"}); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	first := join()
	if err := transfer(a, b, 64<<10, nil); err != nil {
		t.Fatal(err)
	}
	if n := logs.failovers(); n != 0 {
		t.Fatalf("the first path reported %d failovers", n)
	}
	_ = first.Close()
	waitFor(t, func() bool { return len(a.Stats().Paths) == 0 })
	join()
	if err := transfer(a, b, 64<<10, nil); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if n := logs.failovers(); n != 1 {
		t.Fatalf("moving to a joining path reported %d failovers, want 1", n)
	}
}
