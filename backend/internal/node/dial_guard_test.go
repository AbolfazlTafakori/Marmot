package node

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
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
	remote := netip.MustParseAddrPort("127.0.0.1:9444")
	cand := mesh.Candidate{Transport: "tls", Remote: remote}
	same := session.PathMeta{Transport: "tls", Remote: remote.String()}
	other := session.PathMeta{Transport: "tls", Remote: "127.0.0.1:9443"}
	ends := func(t *testing.T, ctx context.Context, within time.Duration) {
		t.Helper()
		select {
		case <-ctx.Done():
		case <-time.After(within):
			t.Fatal("dial not abandoned")
		}
		if !errors.Is(context.Cause(ctx), errDialAbandoned) {
			t.Fatal(context.Cause(ctx))
		}
	}
	stays := func(t *testing.T, ctx context.Context) {
		t.Helper()
		select {
		case <-ctx.Done():
			t.Fatal("abandoned", context.Cause(ctx))
		case <-time.After(2 * outageGrace):
		}
	}
	guard := func(t *testing.T) (*guardSession, *peerLink, context.Context) {
		s, l := newGuardSession(), &peerLink{}
		ctx, release := l.guardDial(context.Background(), s, cand)
		t.Cleanup(release)
		return s, l, ctx
	}
	t.Run("outage already", func(t *testing.T) {
		s := newGuardSession()
		s.suspect.Store(true)
		l := &peerLink{}
		ctx, release := l.guardDial(context.Background(), s, cand)
		defer release()
		if ctx != context.Background() {
			t.Fatal("a dial begun in an outage is bounded elsewhere")
		}
	})
	t.Run("session ends", func(t *testing.T) {
		s, _, ctx := guard(t)
		close(s.done)
		ends(t, ctx, 5*time.Second)
	})
	t.Run("an outage dial wins", func(t *testing.T) {
		_, l, ctx := guard(t)
		l.signalRestored()
		ends(t, ctx, 5*time.Second)
	})
	t.Run("the lost path used its remote", func(t *testing.T) {
		s, l, ctx := guard(t)
		s.suspect.Store(true)
		l.signalPathLoss(same)
		ends(t, ctx, outageGrace+5*time.Second)
	})
	t.Run("the lost path used another remote", func(t *testing.T) {
		s, l, ctx := guard(t)
		s.suspect.Store(true)
		l.signalPathLoss(other)
		stays(t, ctx)
	})
	t.Run("path recovers within the grace", func(t *testing.T) {
		s, l, ctx := guard(t)
		s.suspect.Store(true)
		l.signalPathLoss(same)
		s.suspect.Store(false)
		stays(t, ctx)
	})
	t.Run("release leaves no cause", func(t *testing.T) {
		l := &peerLink{}
		ctx, release := l.guardDial(context.Background(), newGuardSession(), cand)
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
	l.signalPathLoss(session.PathMeta{Transport: "tcp", Remote: "127.0.0.1:1"})
	l.setSession(newGuardSession())
	if _, ok := l.lastLost(); ok {
		t.Fatal("a new session inherited the old one's loss")
	}
}
