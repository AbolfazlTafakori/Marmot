package node

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/mesh"
	"marmot/internal/session"
)

// guardSession is a session whose only path the test turns suspect.
type guardSession struct {
	session.PeerSession
	suspect atomic.Bool
	done    chan struct{}
}

func (s *guardSession) Done() <-chan struct{} { return s.done }

func (s *guardSession) Stats() session.ConnStats {
	return session.ConnStats{Paths: []session.PathInfo{{ID: 1, Suspect: s.suspect.Load()}}}
}

func newGuardSession() *guardSession { return &guardSession{done: make(chan struct{})} }

func TestGuardDial(t *testing.T) {
	t.Run("outage already", func(t *testing.T) {
		s := newGuardSession()
		s.suspect.Store(true)
		l := &peerLink{}
		ctx, release := l.guardDial(context.Background(), s)
		defer release()
		if ctx != context.Background() {
			t.Fatal("a dial begun in an outage is bounded elsewhere")
		}
	})
	t.Run("session ends", func(t *testing.T) {
		s := newGuardSession()
		l := &peerLink{}
		ctx, release := l.guardDial(context.Background(), s)
		defer release()
		close(s.done)
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("dial outlived its session")
		}
		if !errors.Is(context.Cause(ctx), errDialAbandoned) {
			t.Fatal(context.Cause(ctx))
		}
	})
	t.Run("path recovers within the grace", func(t *testing.T) {
		s := newGuardSession()
		l := &peerLink{}
		ctx, release := l.guardDial(context.Background(), s)
		defer release()
		s.suspect.Store(true)
		l.signalPathLoss()
		s.suspect.Store(false)
		// A dial this young keeps the rest of outageDial.
		select {
		case <-ctx.Done():
			t.Fatal("abandoned", context.Cause(ctx))
		case <-time.After(outageGrace):
		}
	})
	t.Run("release leaves no cause", func(t *testing.T) {
		l := &peerLink{}
		ctx, release := l.guardDial(context.Background(), newGuardSession())
		release()
		if errors.Is(context.Cause(ctx), errDialAbandoned) {
			t.Fatal("released dial reported as abandoned")
		}
	})
}

func TestAbandonedDialIsNotTheRoutesFault(t *testing.T) {
	c := mesh.Candidate{Transport: "tcp"}
	reported := 0
	l := &peerLink{plan: mesh.NewPlanner([]mesh.Candidate{c}, nil),
		deps: linkDeps{log: slog.New(slog.DiscardHandler), reportDial: func(mesh.Candidate, bool) { reported++ }}}
	l.fail(c, "standby join failed", errDialAbandoned)
	if len(l.plan.Quarantined()) != 0 || reported != 0 {
		t.Fatal("abandoned dial quarantined its route")
	}
	l.fail(c, "standby join failed", errors.New("refused"))
	if len(l.plan.Quarantined()) != 1 || reported != 1 {
		t.Fatal("real failure not recorded")
	}

	l.keepAbandoned(c)
	if got, ok := l.takeAbandoned(); !ok || got.Key() != c.Key() {
		t.Fatal(got, ok)
	}
	if _, ok := l.takeAbandoned(); ok {
		t.Fatal("abandoned route offered twice")
	}
	l.keepAbandoned(c)
	l.setSession(newGuardSession())
	if _, ok := l.takeAbandoned(); ok {
		t.Fatal("a new session inherited the old one's dial")
	}
}
