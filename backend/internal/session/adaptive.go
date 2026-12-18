package session

import "time"

// laneTrial belongs to one session generation. Only Tune advances it under
// the session mutex. The configured target and the warm pool never change.
type laneTrial struct {
	limit, active, stable int
	count                 int
	testLower             bool
	last, retry           time.Time
	ack, pathSet          uint64
	base, probe           laneWindow
	reason                string
}

type laneWindow struct {
	rate           [3]float64
	delay, fastest [3]time.Duration
}

func middle[T float64 | time.Duration](v [3]T) T {
	return max(min(v[0], v[1]), min(max(v[0], v[1]), v[2]))
}

const minLaneRatio = 1.12

// Use a continuous allowance instead of a whole delayed ACK interval
// appearing at 30% gain. Both rates are medians, so a single burst cannot
// earn credit. A plateau earns none, and the original upper bound holds.
func laneDelayBudget(base time.Duration, before, after float64) time.Duration {
	budget := max(5*time.Millisecond, base/4)
	if before <= 0 || after <= minLaneRatio*before {
		return budget
	}
	const fullRatio = 1.30
	if after >= fullRatio*before {
		return budget + maxAckDelay
	}
	fraction := (after/before - minLaneRatio) / (fullRatio - minLaneRatio)
	return budget + time.Duration(fraction*float64(maxAckDelay))
}

// Compare adjacent lane counts under sustained demand. A throughput plateau
// plus extra queueing is evidence of contention, not proof of physical topology.
func (a *laneTrial) tick(now time.Time, ack, set uint64, limit int, delay, fastest time.Duration) {
	if limit < 2 {
		*a = laneTrial{}
		return
	}
	if a.limit != limit || a.pathSet != set {
		*a = laneTrial{limit: limit, active: 1, stable: 1, pathSet: set, last: now, ack: ack, reason: "baseline"}
		return
	}
	dt := now.Sub(a.last)
	if dt <= 0 {
		return
	}
	previous := a.ack
	a.last, a.ack = now, ack
	if dt > 3*time.Second || ack < previous || delay <= 0 || fastest <= 0 || float64(ack-previous) < 32768*dt.Seconds() {
		a.count = 0
		if a.active != a.stable {
			a.reason = "insufficient-data"
		}
		a.active = a.stable
		return
	}
	if now.Before(a.retry) {
		return
	}
	if a.count == 0 && (a.stable == limit || a.testLower) {
		// Retest the marginal lane when conditions change. Do not retain a
		// measurement from a previous traffic burst as a permanent baseline.
		a.active = a.stable - 1
		a.reason = "baseline"
		a.count = 1
		return
	}

	rate := float64(ack-previous) / dt.Seconds()
	if a.count == 0 {
		a.count = 1
	}
	i := a.count - 1
	a.count++
	switch {
	case i < 3:
		a.base.rate[i], a.base.delay[i] = rate, delay
		if i == 2 {
			a.active++
			a.reason = "probing"
		}
	case i == 3: // discard a window with bytes still in flight on the old set
	case i < 7:
		a.probe.rate[i-4], a.probe.delay[i-4], a.probe.fastest[i-4] = rate, delay, fastest
		if i != 6 {
			return
		}
		before, after := middle(a.base.rate), middle(a.probe.rate)
		low, high := middle(a.base.delay), middle(a.probe.delay)
		gain := after >= minLaneRatio*before
		budget := laneDelayBudget(low, before, after)
		inflated := high >= low+budget
		switch {
		// A slow lane alone does not implicate the common queue. Require
		// even the fastest path to exhibit at least half the observed rise.
		case !gain && inflated && middle(a.probe.fastest) >= low+max(budget, (high-low)/2):
			a.reason = "shared-queue-suspected"
		case inflated:
			a.reason = "latency-cost"
		case !gain:
			a.reason = "no-gain"
		default:
			a.reason = "gain"
		}
		if inflated || !gain {
			a.active--
		}
		a.testLower = a.active > 1 && (inflated || !gain)
		a.stable = a.active
		a.count = 0
		a.retry = now.Add(30 * time.Second)
	}
}

func (s *MPSession) adaptLocked(t Tuning) {
	if t.LaneCeiling < 2 {
		s.trial = laneTrial{}
		return
	}
	direct := s.healthyDirectLocked()
	var delay, fastest time.Duration
	var set uint64
	usable := 0
	for _, p := range s.order {
		if !s.usableLocked(p, direct) {
			continue
		}
		usable++
		// Commutative fingerprint: rank changes alone must not restart a trial.
		set += (p.id + 1) * (p.id + 17)
		if usable <= max(1, s.trial.active) {
			delay = max(delay, p.srtt)
			if usable == 1 || p.srtt < fastest {
				fastest = p.srtt
			}
		}
	}
	s.trial.tick(t.Now, s.acked, set, min(usable, t.LaneCeiling), delay, fastest)
}

func (s *MPSession) activeLimitLocked() int {
	if s.trial.active > 0 {
		return s.trial.active
	}
	return max(1, s.cfg.TargetActiveLanes)
}
