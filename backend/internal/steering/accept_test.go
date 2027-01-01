package steering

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
func (l *brokenListener) Close() error { l.closed.Store(true); return nil }

func TestAcceptFailureDoesNotSpin(t *testing.T) {
	l := &brokenListener{}
	ctx, cancel := context.WithCancel(context.Background())
	p := &port{s: &Steering{log: slog.New(slog.DiscardHandler)}, tcp: l, ctx: ctx, cancel: cancel, conns: map[net.Conn]struct{}{}}
	p.setRule(Rule{Port: 1})
	p.start()
	time.Sleep(300 * time.Millisecond)
	calls := l.calls.Load()
	done := make(chan struct{})
	go func() { p.close(); close(done) }()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("close did not end the accept loop")
	}
	if calls > 20 {
		t.Fatalf("Accept called %d times in 300 ms", calls)
	}
}
