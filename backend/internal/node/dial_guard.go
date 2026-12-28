package node

import (
	"context"
	"errors"
	"time"

	"marmot/internal/mesh"
	"marmot/internal/session"
)

// outageGrace is the least a dial in progress is still given when its route
// just lost the last path, so that one about to complete, or a path that
// turned suspect for a moment, does not cost a second dial.
const outageGrace = 500 * time.Millisecond

// errDialAbandoned means a maintenance dial was cut short because of what
// happened to the session while it ran. It says nothing about the route.
var errDialAbandoned = errors.New("dial abandoned: no longer of use")

// guardDial ends a maintenance dial, begun while a path was up, that has lost
// its purpose: the session ended; an outage dial brought the session back
// meanwhile; or the last path went and the dial goes to the very remote that
// path used, so it gets outageGrace and no more. A dial to another remote
// keeps its full time, since the outage dials run beside it. The returned
// function releases the guard and waits for it.
func (l *peerLink) guardDial(ctx context.Context, s session.PeerSession, c mesh.Candidate) (context.Context, func()) {
	if !pathsUp(s.Stats()) {
		return ctx, func() {}
	}
	_, restored := l.outageSignals()
	ctx, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var grace <-chan time.Time
		for {
			// Take the signal before looking, so that no loss is missed.
			lost, _ := l.outageSignals()
			if grace == nil && !pathsUp(s.Stats()) && l.lostRemote(c) {
				grace = time.After(outageGrace)
			}
			select {
			case <-lost:
				continue
			case <-grace:
				if pathsUp(s.Stats()) {
					grace = nil
					continue
				}
			case <-restored:
			case <-s.Done():
			case <-ctx.Done():
				return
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

// outageSignals returns the channels closed at the next path loss and when an
// outage dial next wins.
func (l *peerLink) outageSignals() (lost, restored <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.pathLost == nil {
		l.pathLost = make(chan struct{})
	}
	if l.restored == nil {
		l.restored = make(chan struct{})
	}
	return l.pathLost, l.restored
}

// signalPathLoss records the route of a path that turned suspect or went down
// and wakes those waiting for it.
func (l *peerLink) signalPathLoss(meta session.PathMeta) {
	r := routeOf(meta)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lost = &r
	if l.pathLost != nil {
		close(l.pathLost)
		l.pathLost = nil
	}
}

func (l *peerLink) signalRestored() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.restored != nil {
		close(l.restored)
		l.restored = nil
	}
}

func (l *peerLink) lastLost() (mesh.Route, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lost == nil {
		return mesh.Route{}, false
	}
	return *l.lost, true
}

// lostRemote reports whether c dials the remote of the latest lost path.
func (l *peerLink) lostRemote(c mesh.Candidate) bool {
	r, ok := l.lastLost()
	return ok && r.Remote == c.Remote && r.Via == c.Via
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
