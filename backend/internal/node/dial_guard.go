package node

import (
	"context"
	"errors"
	"time"

	"marmot/internal/mesh"
	"marmot/internal/session"
)

// outageGrace is the least a dial in progress is still given once the last
// path is gone, so that one about to complete, or a path that turned suspect
// for a moment, does not cost a second dial.
const outageGrace = 500 * time.Millisecond

// errDialAbandoned means a maintenance dial was cut short because the session
// lost its last path while it ran. It says nothing about the route.
var errDialAbandoned = errors.New("dial abandoned: no path is up")

// guardDial bounds a maintenance dial begun while a path was up. Such a dial
// has the full dialTimeout, and maintenance waits for it; if the last path
// goes meanwhile, nothing could look for a new one until it gave up. From
// then on the dial gets what one begun in the outage would have got, counted
// from its start, and at least outageGrace. A session that ends abandons it
// at once. The returned function releases the guard and waits for it.
func (l *peerLink) guardDial(ctx context.Context, s session.PeerSession) (context.Context, func()) {
	if !pathsUp(s.Stats()) {
		return ctx, func() {} // begun in an outage: fillOne bounds it
	}
	started := time.Now()
	ctx, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			// Take the signal before looking, so that no loss is missed.
			lost := l.pathLossSignal()
			if pathsUp(s.Stats()) {
				select {
				case <-lost:
					continue
				case <-s.Done():
				case <-ctx.Done():
					return
				}
			} else {
				t := time.NewTimer(max(outageDial-time.Since(started), outageGrace))
				select {
				case <-t.C:
					if pathsUp(s.Stats()) {
						continue
					}
				case <-s.Done():
					t.Stop()
				case <-ctx.Done():
					t.Stop()
					return
				}
			}
			cancel(errDialAbandoned)
			return
		}
	}()
	return ctx, func() {
		cancel(nil)
		<-done
	}
}

// pathLossSignal returns a channel closed at the next path loss.
func (l *peerLink) pathLossSignal() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.pathLost == nil {
		l.pathLost = make(chan struct{})
	}
	return l.pathLost
}

// signalPathLoss wakes the dial guards: a path turned suspect or went down.
func (l *peerLink) signalPathLoss() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.pathLost != nil {
		close(l.pathLost)
		l.pathLost = nil
	}
}

// keepAbandoned remembers the route of an abandoned dial. It was chosen as
// different from the paths that have since been lost, and may well work
// again by now, so it is the first one tried in the outage.
func (l *peerLink) keepAbandoned(c mesh.Candidate) {
	l.mu.Lock()
	l.abandoned = &c
	l.mu.Unlock()
}

func (l *peerLink) takeAbandoned() (mesh.Candidate, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.abandoned == nil {
		return mesh.Candidate{}, false
	}
	c := *l.abandoned
	l.abandoned = nil
	return c, true
}

// ended reports whether the session is over.
func ended(s session.PeerSession) bool {
	select {
	case <-s.Done():
		return true
	default:
		return false
	}
}
