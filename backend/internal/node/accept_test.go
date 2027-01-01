package node

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/transport"
)

// brokenListener fails every Accept, as a process out of file descriptors
// does, until it is closed.
type brokenListener struct {
	calls  atomic.Int64
	closed atomic.Bool
}

func (l *brokenListener) Accept() (transport.Conn, error) {
	if l.closed.Load() {
		return nil, net.ErrClosed
	}
	l.calls.Add(1)
	return nil, errors.New("too many open files")
}
func (l *brokenListener) Addr() net.Addr { return &net.TCPAddr{} }
func (l *brokenListener) Close() error   { l.closed.Store(true); return nil }

func TestInterListenerAcceptFailureDoesNotSpin(t *testing.T) {
	l := &brokenListener{}
	il := &interListener{l: l, sem: make(chan struct{}, 1)}
	il.wg.Add(1)
	go il.acceptLoop(context.Background(), nil, slog.New(slog.DiscardHandler))
	time.Sleep(300 * time.Millisecond)
	calls := l.calls.Load()
	done := make(chan struct{})
	go func() { il.close(); close(done) }()
	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("close did not end the accept loop")
	}
	if calls > 20 {
		t.Fatalf("Accept called %d times in 300 ms", calls)
	}
}
