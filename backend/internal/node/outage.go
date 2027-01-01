package node

import (
	"context"
	"errors"
	"time"

	"marmot/internal/crypto"
	"marmot/internal/mesh"
	"marmot/internal/session"
)

// watchOutage dials for a session that has no path up, on its own goroutine,
// so that a dial the maintain loop is waiting on never delays it. It returns
// a function that stops the watcher and waits for it and its dials.
func (l *peerLink) watchOutage(ctx context.Context, s session.PeerSession) func() {
	wctx, cancel := context.WithCancel(ctx)
	stopOnEnd := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(stopOnEnd)
		select {
		case <-s.Done():
			cancel()
		case <-wctx.Done():
		}
	}()
	go func() {
		defer close(done)
		var again <-chan time.Time // armed while the outage lasts
		for {
			// Take the signal before looking, so that no loss is missed.
			lost, _ := l.outageSignals()
			if pathsUp(s.Stats()) {
				again = nil
			} else {
				if again == nil {
					l.relax(0) // the outage begins: every route gets a try
				}
				again = time.After(l.dialOutage(wctx, s))
			}
			select {
			case <-wctx.Done():
				return
			case <-lost:
			case <-again:
			}
		}
	}()
	return func() {
		cancel()
		<-done
		<-stopOnEnd
	}
}

// dialOutage races the routes for one new path, holding one of the node's
// reconnect slots if one is free, and returns when to try again should the session still
// have no path up.
func (l *peerLink) dialOutage(ctx context.Context, s session.PeerSession) time.Duration {
	st := s.Stats()
	join, rotate := l.demand(s, st)
	if !join {
		return outageCheck
	}
	// Streams are waiting, so never queue behind peers that are down and hold
	// every slot. Without one, try fewer routes at a time: two, so that one
	// silent route still does not hold up another.
	routesAtOnce := raceLimit
	if l.deps.reconnectBudget.try() {
		defer l.deps.reconnectBudget.release()
	} else {
		routesAtOnce = 2
	}
	// What was just lost goes last: it is the least likely to work.
	avoid := routes(st)
	if r, ok := l.lastLost(); ok {
		avoid = append(avoid, r)
	}
	win, wait := l.race(ctx, routesAtOnce, avoid, func(ctx context.Context, c mesh.Candidate) establishResult {
		ctx, cancel := context.WithTimeout(ctx, outageDial)
		defer cancel()
		err := l.dialAndJoin(ctx, s, c, rotate)
		if errors.Is(err, crypto.ErrUnknownSession) {
			// The route works; dialAndJoin dealt with the session.
			return establishResult{cand: c}
		}
		return establishResult{cand: c, ok: err == nil, what: "standby join failed", err: err}
	})
	if win.ok {
		l.signalRestored()
		l.kick()
	}
	l.relax(outageRetry)
	if wait <= 0 {
		return outageCheck
	}
	return min(wait, outageCheck)
}
