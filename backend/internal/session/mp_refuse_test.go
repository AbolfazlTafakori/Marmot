package session

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

// A peer that opens more streams than are accepted gets the surplus refused:
// the opener's read ends instead of waiting for a reader that never comes.
func TestStreamBeyondTheAcceptBacklogIsRefused(t *testing.T) {
	a, b := newV2Datagram(t, 1, 0, 0, 0)
	s := b.(*MPSession)
	s.mu.Lock()
	s.acceptQ = make(chan *mpStream, 1)
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, err := a.OpenStream(ctx, testHeader)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	waitFor(t, func() bool { return len(s.acceptQ) == 1 })
	second, err := a.OpenStream(ctx, testHeader)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Close() }()
	_ = second.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := second.Read(make([]byte, 1)); err == nil || !errors.Is(err, io.EOF) && !errors.Is(err, ErrStreamReset) {
		t.Fatal("surplus stream not refused:", err)
	}
	// The accepted one is untouched.
	st, _, err := b.AcceptStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
}
