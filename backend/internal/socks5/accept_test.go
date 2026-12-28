package socks5

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// brokenListener fails every Accept, as a process out of file descriptors does.
type brokenListener struct {
	calls  atomic.Int64
	closed atomic.Bool
}

func (l *brokenListener) AcceptTCP() (*net.TCPConn, error) {
	if l.closed.Load() {
		return nil, net.ErrClosed
	}
	l.calls.Add(1)
	return nil, errors.New("too many open files")
}
func (l *brokenListener) Addr() net.Addr { return &net.TCPAddr{} }
func (l *brokenListener) Close() error   { l.closed.Store(true); return nil }

func TestAcceptFailureDoesNotSpin(t *testing.T) {
	l := &brokenListener{}
	ctx, end := context.WithCancel(context.Background())
	s := &Server{ln: l, ctx: ctx, end: end, log: slog.New(slog.DiscardHandler), conns: map[net.Conn]struct{}{}}
	s.wg.Add(1)
	go s.acceptLoop()
	time.Sleep(300 * time.Millisecond)
	calls := l.calls.Load()
	done := make(chan struct{})
	go func() { _ = s.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		// Only a loop that ignores the close can take this long.
		t.Fatal("Close did not end the accept loop")
	}
	if calls > 20 {
		t.Fatalf("Accept called %d times in 300 ms", calls)
	}
}
