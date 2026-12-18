package session

import (
	"time"
)

// timerTick is how often housekeeping runs the loss and probe timers of
// every path. A path's writer runs them too, but it may sit in a write
// that a blackholed TCP path never completes.
const timerTick = 10 * time.Millisecond

// housekeeping runs path timers, drops paths that stopped making
// progress, samples loss, re-ranks paths and frees streams whose peer went
// quiet. It does no I/O, so a path whose writes hang is still noticed.
func (s *MPSession) housekeeping() {
	defer s.wg.Done()
	t := time.NewTicker(timerTick)
	defer t.Stop()
	lastSample := time.Now()
	lastScan := lastSample
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
		}
		s.mu.Lock()
		now := time.Now()
		gap := now.Sub(lastScan)
		lastScan = now
		var dead []*mpPath
		for _, p := range s.paths {
			s.onTimersLocked(p, now)
			if s.watchdogExpiredLocked(p, now, gap) {
				dead = append(dead, p)
			}
		}
		if now.Sub(lastSample) >= time.Second {
			lastSample = now
			for _, p := range s.paths {
				p.sampleLoss()
			}
			s.reorderLocked()
			s.sweepStreamsLocked(now)
		}
		s.mu.Unlock()
		for _, p := range dead {
			s.pathFailed(p, errPathTimeout)
		}
	}
}

// After a long local scheduling pause let readers process queued replies.
// Grant one bounded probe window per continuous stall. Do not reset the
// peer's progress clocks or delay loss recovery on the remaining paths.
func (s *MPSession) watchdogExpiredLocked(p *mpPath, now time.Time, gap time.Duration) bool {
	if !s.stalledLocked(p, now) {
		p.watchdogRetry = time.Time{}
		return false
	}
	if !p.watchdogRetry.IsZero() {
		return !now.Before(p.watchdogRetry)
	}
	// A single reader can also be starved during rotation. Probe every
	// stalled path once, with extra time only after delayed local scans.
	grace := max(2*timerTick, s.cfg.ProbeInterval)
	if gap >= max(3*timerTick, s.cfg.DeadAfter/4) {
		grace *= 2
	}
	// A busy ordered stream can have a probe behind an entire window of
	// data and ACKs. Allow it to drain once, without delaying retransmits
	// or changing the probe deadline used to route around a failed path.
	grace = min(grace, 250*time.Millisecond)
	if !p.datagram {
		// The oldest ACK can be behind a full send window even though
		// packets continue arriving in the opposite direction. Do not
		// discard a TCP path before its first round trip can complete.
		if !p.anyAcked || p.elicitCount > 1 || p.pto() > s.cfg.DeadAfter/2 {
			grace = max(grace, min(2*s.cfg.DeadAfter, max(s.cfg.DeadAfter, 2*p.pto()), time.Second))
		}
	}
	p.watchdogRetry = now.Add(grace)
	p.needProbe = true
	signal(p.wake)
	return false
}

// stalledLocked reports whether p made no progress for DeadAfter: nothing
// received, or data outstanding and nothing acknowledged.
func (s *MPSession) stalledLocked(p *mpPath, now time.Time) bool {
	if now.Sub(p.lastRecv) > s.cfg.DeadAfter {
		return true
	}
	return p.elicitCount > 0 && now.Sub(p.progressBase()) > s.cfg.DeadAfter
}

// sweepStreamsLocked frees streams closed locally long ago whose peer
// never ended its direction; a well-behaved peer always does.
func (s *MPSession) sweepStreamsLocked(now time.Time) {
	for _, st := range s.streams {
		if !st.closedAt.IsZero() && now.Sub(st.closedAt) > streamLinger {
			s.freeLocked(st)
		}
	}
}
