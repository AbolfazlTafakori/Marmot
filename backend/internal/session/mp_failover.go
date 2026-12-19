package session

import (
	"errors"
	"time"

	"marmot/internal/frame"
)

// ErrPeerUnavailable wakes local streams when an authenticated path broke,
// the same endpoint refused a reconnect and a standby has answered a probe.
// Stream bytes must never be replayed into another peer's session.
var ErrPeerUnavailable = errors.New("session: primary unavailable, retry on standby")

// routingStall is a soft hint for new streams only. A single delayed RTT
// sample can inflate PTO long after recovery. Keep retransmission and resume
// timers intact, but prefer a ready standby when outstanding work has seen
// neither an ACK nor inbound data for several normal round trips.
func (p *mpPath) routingStall(now time.Time) time.Time {
	if !p.hasRTT || !p.elicitingInFlight() {
		return time.Time{}
	}
	budget := max(150*time.Millisecond, 3*p.srtt+maxAckDelay)
	if now.Sub(p.lastRecv) < budget || now.Sub(p.lastProgress) < budget {
		return time.Time{}
	}
	base := p.progressBase()
	if now.Sub(base) < budget {
		return time.Time{}
	}
	return base.Add(budget)
}

// BeginFailoverCheck consumes a recent failure once. Ordered lanes need
// time to drain queued writes. Independent datagram probes can instead use
// two rounds of twice the smoothed RTT plus delayed ACK allowance.
func (s *MPSession) BeginFailoverCheck(id uint64) (time.Time, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.closed || !s.checkStarted.IsZero() || s.brokenAt.IsZero() || now.Sub(s.brokenAt) > s.cfg.DeadAfter ||
		s.brokenID != id || s.lastJoin.After(s.brokenAt) {
		return time.Time{}, 0
	}
	s.checkStarted = now
	s.secondProbe = time.Time{}
	grace := 350 * time.Millisecond
	for _, p := range s.paths {
		window := 3 * p.pto()
		if p.datagram && p.hasRTT {
			window = min(window, 4*(p.srtt+maxAckDelay))
		}
		grace = max(grace, window)
		p.needProbe = true
		signal(p.wake)
	}
	return now, grace
}

// RepeatFailoverProbe requires an actual first transmission on each
// remaining datagram lane. A blocked writer cannot serve as evidence.
func (s *MPSession) RepeatFailoverProbe(since time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.checkCurrentLocked(since) || !s.secondProbe.IsZero() {
		return false
	}
	for _, p := range s.paths {
		if p.lastRecv.After(since) || p.lastProgress.After(since) || (p.datagram && !p.flushedElicit.After(since)) {
			return false
		}
	}
	s.secondProbe = time.Now()
	for _, p := range s.paths {
		p.needProbe = true
		signal(p.wake)
	}
	return true
}

func (s *MPSession) checkCurrentLocked(since time.Time) bool {
	return !s.closed && s.checkStarted.Equal(since) && !s.lastJoin.After(since) && !since.IsZero() && time.Since(since) <= s.cfg.DeadAfter
}

// ProbeStandby requests an authenticated round trip without sending an OPEN.
func (s *MPSession) ProbeStandby() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.paths {
		if p.healthy() {
			p.needProbe = true
			signal(p.wake)
		}
	}
}

// StandbyConfirmed requires positive ACK progress after the check started.
func (s *MPSession) StandbyConfirmed(since time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.paths {
		if !s.closed && p.healthy() && p.anyAcked && p.lastProgress.After(since) {
			return true
		}
	}
	return false
}

// Stranded is a snapshot for avoiding unnecessary network checks.
func (s *MPSession) Stranded(since time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.strandedLocked(since)
}

func (s *MPSession) strandedLocked(since time.Time) bool {
	if !s.checkCurrentLocked(since) {
		return false
	}
	for _, p := range s.paths {
		if p.lastRecv.After(since) || p.lastProgress.After(since) {
			return false
		}
		if p.datagram {
			if s.secondProbe.IsZero() || !p.flushedElicit.After(s.secondProbe) {
				return false
			}
		} else if !p.suspect || p.ptoCount < 2 {
			return false
		}
	}
	return true
}

// EndIfStranded repeats the decision under the lock shared with path joins
// and ACKs. A lane that recovered during the probe wins.
func (s *MPSession) EndIfStranded(since time.Time) bool {
	s.mu.Lock()
	if !s.strandedLocked(since) {
		s.mu.Unlock()
		return false
	}
	s.shutdownLocked(ErrPeerUnavailable, frame.CloseNormal, false)
	return true
}
