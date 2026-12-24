package session

import (
	"math"
	"time"
)

// Pacing and path measurement of v2. A path that must pace itself (plain
// UDP) sends at the delivery rate it measured, not at window/RTT: a window
// of twice the path's capacity then absorbs ACK jitter without turning
// into a standing queue, which every small flow on the lane would feel as
// ping.

const (
	paceBurst   = 10                   // least burst, in full packets
	paceQuantum = 2 * time.Millisecond // sleep granularity a burst must cover
	paceWakeup  = time.Millisecond     // send at least this much at a time
	rateRounds  = 10                   // round trips the rate maximum remembers

	startupGain = 2.77 // doubles the rate every round trip
	fullGrowth  = 1.25 // less growth than this means the pipe is full
	fullRounds  = 3
	probeWins   = 2 // probes in a row that found more before startup resumes
	probeWon    = 1.12
	drainGain   = 0.88

	minRTTWindow  = 10 * time.Second
	rerouteWindow = time.Second     // the same, for a path that is suddenly much longer
	probeRTTLimit = 3 * time.Second // give up draining a path after this

	lossEpochMin  = 32   // packets needed to judge a loss rate
	lossCountMin  = 3    // fewer lost ones say nothing
	lossTolerated = 0.02 // random loss, unless the queue has grown too
	lossExcessive = 0.15 // a policer drops without queueing
)

// probeGains are the pacing gains of one cycle: probe for more, drain what
// the probe queued, then cruise. Each phase lasts a round trip.
var probeGains = [...]float64{1.25, 0.75, 1, 1, 1, 1, 1, 1}

// pacer is the send-rate model of a self-paced path.
type pacer struct {
	rounds    [rateRounds]float64 // best delivery rate of recent rounds
	round     int
	newRound  bool   // the next accepted sample starts a round
	roundEnd  int64  // delivered count that ends the current round
	limited   bool   // samples measure the application, not the path ...
	limitedTo uint64 // ... until this packet number is acknowledged
	firstSent time.Time

	full     bool // startup is over
	fullRate float64
	fullFor  int
	phase    int
	phaseAt  time.Time
	probeAt  time.Time // when the probe not judged yet began
	probed   float64   // rate then
	wins     int       // probes in a row that found more
	lost     bool      // a packet was lost since the last round ended
}

// rate is the estimated bottleneck rate in bytes per second.
func (c *pacer) rate() float64 {
	best := 0.0
	for _, r := range c.rounds {
		best = max(best, r)
	}
	return best
}

// stampSend records the rate-sampling state a packet leaves with. A path
// that was idle starts its interval now, or the pause would count as slow
// delivery.
func (p *mpPath) stampSend(sp *sentPacket, now time.Time) {
	if p.pace && p.elicitCount == 0 {
		p.deliveredAt, p.pacer.firstSent = now, now
	}
	sp.delivered, sp.deliveredAt = p.delivered, p.deliveredAt
	sp.firstSent, sp.limited = p.pacer.firstSent, p.pacer.limited
}

// markIdle notes that the sender ran out of data: until what is in flight
// is delivered, samples measure the application and not the path. Packet
// numbers mark the end: byte counts would not, since ACK-only packets are
// delivered without ever being in flight.
func (p *mpPath) markIdle() {
	if p.pace {
		p.pacer.limited, p.pacer.limitedTo = true, p.nextPN
	}
}

// sampleRate takes a delivery-rate sample from an acknowledged packet; the
// caller has already added it to p.delivered. The interval is the longer
// of sending and acknowledging, so compressed ACKs cannot inflate it.
func (p *mpPath) sampleRate(sp *sentPacket, now time.Time) {
	c := &p.pacer
	dt := max(now.Sub(sp.deliveredAt), sp.at.Sub(sp.firstSent))
	c.firstSent = sp.at
	if c.limited && sp.pn >= c.limitedTo {
		c.limited = false
	}
	ended := sp.delivered >= c.roundEnd
	if ended {
		c.roundEnd, c.newRound = p.delivered, true
	}
	idle := sp.limited && !p.saturated()
	if dt > 0 && dt >= p.minRTT {
		rate := float64(p.delivered-sp.delivered) / dt.Seconds()
		// An idle-limited sample is only a lower bound.
		if !idle || rate >= c.rate() {
			if c.newRound {
				c.newRound = false
				c.round = (c.round + 1) % rateRounds
				c.rounds[c.round] = 0
			}
			c.rounds[c.round] = max(c.rounds[c.round], rate)
		}
	}
	if ended && !c.full && p.queued() > p.queueAim() {
		// The pipe is full, by us or by our other lanes.
		c.full, c.phase, c.phaseAt = true, 1, now
	}
	if ended && !idle && !c.full {
		if r := c.rate(); r >= c.fullRate*fullGrowth {
			c.fullRate, c.fullFor = r, 0
		} else if c.lost || p.queueing(p.latestRTT) {
			// Sending above the capacity must queue or lose something. A
			// rate that merely stays flat is a sender with little to say,
			// and taking it for the capacity would throttle the next
			// transfer to it.
			if c.fullFor++; c.fullFor >= fullRounds {
				c.full, c.phase, c.phaseAt = true, 1, now // drain first
			}
		}
	}
	p.advancePhase(now)
	if ended {
		c.lost = false
	}
}

// saturated reports whether the path is queueing under a load of its own,
// even though the sender stopped for lack of data. Streams at their flow
// control limit do that: they pause, but never leave the path idle.
func (p *mpPath) saturated() bool {
	return p.queueing(p.latestRTT) &&
		float64(p.inflight) >= p.pacer.rate()*p.baseRTT().Seconds()/2
}

// queueing reports whether an RTT shows more than propagation and jitter.
func (p *mpPath) queueing(rtt time.Duration) bool {
	base := p.baseRTT()
	return p.hasRTT && rtt > base+max(base/8, 5*time.Millisecond)
}

func (p *mpPath) advancePhase(now time.Time) {
	c := &p.pacer
	if !c.full {
		return
	}
	rt := max(p.baseRTT(), time.Millisecond)
	// The packets of a probe are acknowledged a round trip after they left,
	// so what it found shows only after two. One that found more without
	// queueing means the estimate is far too low, not a little: other flows
	// left, or it was taken while they filled the path. Probe again at once,
	// then start over.
	if !c.probeAt.IsZero() && now.Sub(c.probeAt) >= 2*rt+rt/4 {
		c.probeAt = time.Time{}
		if !c.lost && p.queued() <= p.queueAim() && c.rate() >= probeWon*c.probed {
			if c.wins++; c.wins >= probeWins {
				c.full, c.fullRate, c.fullFor, c.wins = false, 0, 0, 0
				return
			}
			c.startProbe(now)
			return
		}
		c.wins = 0
	}
	spent := now.Sub(c.phaseAt)
	next := spent >= rt
	if c.phase == 1 {
		next = float64(p.inflight) <= c.rate()*rt.Seconds() || spent >= 4*rt
	}
	if !next {
		return
	}
	if c.phase == len(probeGains)-1 {
		c.startProbe(now)
		return
	}
	c.phase, c.phaseAt = c.phase+1, now
}

// scale corrects the estimate by f.
func (c *pacer) scale(f float64) {
	for i := range c.rounds {
		c.rounds[i] *= f
	}
	c.probeAt = time.Time{} // it can no longer be judged
}

func (c *pacer) startProbe(now time.Time) {
	c.phase, c.phaseAt, c.probeAt, c.probed = 0, now, now, c.rate()
}

// paceRate is the current sending rate in bytes per second.
func (p *mpPath) paceRate() float64 {
	c := &p.pacer
	byWindow := 1.25 * float64(p.cwnd) / max(p.rtt(), time.Millisecond).Seconds()
	rate := c.rate()
	if rate == 0 {
		return byWindow
	}
	if !c.full {
		return max(startupGain*rate, byWindow)
	}
	gain := probeGains[c.phase]
	if p.epoch.cut {
		gain = min(gain, 1) // do not probe while answering congestion
	}
	if gain == 1 && p.queueing(p.latestRTT) {
		// The rate is a maximum and so a few percent high. Give back what
		// that queued, but no more: a deeper cut would hand the path to
		// any flow that fills buffers.
		gain = drainGain
	}
	return gain * rate
}

// burst is how many bytes may leave back to back. Timers wake about a
// millisecond late, so a fixed burst would cap the rate of a fast path.
func (p *mpPath) burst(rate float64) float64 {
	return max(float64(paceBurst*p.maxBody), rate*paceQuantum.Seconds())
}

// paceRefill adds the budget earned since the last refill (ADR-0016 §5).
func (p *mpPath) paceRefill(now time.Time) {
	if !p.pace {
		return
	}
	rate := p.paceRate()
	p.tokens = math.Min(p.tokens+rate*now.Sub(p.paceAt).Seconds(), p.burst(rate))
	p.paceAt = now
}

// paceReady reports whether a full packet may leave now. A lane that ran out
// of budget waits for a batch: otherwise it would leave packet by packet, one
// system call and one wake-up each.
func (p *mpPath) paceReady() bool {
	if !p.pace {
		return true
	}
	if p.paceHeld {
		if p.tokens < p.paceBatch(p.paceRate()) {
			return false
		}
		p.paceHeld = false
	}
	if p.tokens < float64(p.maxBody) {
		p.paceHeld = true
		return false
	}
	return true
}

// paceBatch is the budget a held lane waits for: what the path carries in a
// millisecond, but never more than the budget can hold.
func (p *mpPath) paceBatch(rate float64) float64 {
	return min(max(float64(p.maxBody), rate*paceWakeup.Seconds()), p.burst(rate))
}

// paceWait is how long until a full packet may leave.
func (p *mpPath) paceWait() time.Duration {
	if p.paceReady() {
		return 0
	}
	rate := p.paceRate()
	return time.Duration((p.paceBatch(rate) - p.tokens) / rate * float64(time.Second))
}

// rttProbe re-measures the propagation delay. The minimum RTT sizes the
// window, so one kept forever starves a path whose route became longer.
// Letting it simply expire would instead learn our own queue as distance:
// the path is drained first.
type rttProbe struct {
	freshAt time.Time     // when a sample last came close to minRTT
	since   time.Time     // probing since, zero if not
	lowest  time.Duration // least sample since lowAt
	lowAt   time.Time     // when the current rerouteWindow began
	above   int           // rerouteWindows in a row without a sample near the base
	rushed  time.Time     // last probe that did not wait minRTTWindow
	drained time.Time     // packets sent from here on see an empty path
	shared  bool          // another lane on the route has not drained yet
}

// probeWindow is the window that empties the path's queue.
func (p *mpPath) probeWindow() int {
	bdp := p.maxRate(p.probe.since) * p.minRTT.Seconds()
	return max(2*p.maxBody, int(bdp/2))
}

// checkMinRTT follows observeRTT with a sample of a packet sent at sentAt.
func (p *mpPath) checkMinRTT(sample time.Duration, sentAt, now time.Time) {
	r := &p.probe
	// Close enough that a route a little longer is noticed in the end.
	near := sample <= p.minRTT+p.minRTT/32+time.Millisecond
	switch {
	case near || r.freshAt.IsZero():
		*r = rttProbe{freshAt: now, rushed: r.rushed}
	case r.since.IsZero():
		if r.lowAt.IsZero() {
			r.lowest, r.lowAt = sample, now
		}
		r.lowest = min(r.lowest, sample)
		stale := now.Sub(r.freshAt)
		// Our own queue rarely triples the round trip for a whole second;
		// a new route does, and the old distance would starve it.
		judged := now.Sub(r.lowAt) >= rerouteWindow
		longer := judged && r.lowest > 3*p.minRTT+10*time.Millisecond &&
			now.Sub(r.rushed) >= minRTTWindow
		if longer {
			r.rushed = now
		}
		if longer || stale >= minRTTWindow {
			r.since = now
		} else if judged {
			// A lane cruises below the rate most of the time, so a queue of
			// its own is gone within a second. One that never is, is not.
			if r.above++; !p.queueing(r.lowest) {
				r.above = 0
			} else if r.above >= 2 {
				r.above = 0
				p.rebase(r.lowest)
			}
			// One late packet of the old route must not hide the new one.
			r.lowAt = time.Time{}
		}
	case r.drained.IsZero():
		if p.inflight <= p.probeWindow() && !r.shared {
			r.drained = now
		} else if now.Sub(r.since) >= probeRTTLimit {
			*r = rttProbe{freshAt: now, rushed: r.rushed}
		}
	case !sentAt.Before(r.drained):
		longer := sample > p.minRTT+p.minRTT/2+5*time.Millisecond
		p.minRTT, p.queue.base = sample, sample
		*r = rttProbe{freshAt: now, rushed: r.rushed}
		if longer {
			// The window was too small for this path: find its rate again.
			// Not otherwise: every lane of the route measures now, and all
			// of them searching at once would flood it.
			p.pacer.full, p.pacer.fullRate, p.pacer.fullFor = false, 0, 0
		}
	}
}

// lossEpoch counts what became of the packets of about one round trip.
type lossEpoch struct {
	end         uint64 // first packet number of the next epoch
	acked, lost int
	cut         bool // the window was cut since the last loss sample
}

// judgeLoss ends the epoch once pn, newly acknowledged, belongs to the
// next one. Loss a queue did not cause is the path's own: FEC and
// retransmission repair it, and slowing down would not lower it.
func (p *mpPath) judgeLoss(pn uint64, now time.Time) {
	e := &p.epoch
	total := e.acked + e.lost
	if !p.datagram || pn < e.end || total < lossEpochMin {
		return
	}
	rate, few := float64(e.lost)/float64(total), e.lost < lossCountMin
	e.end, e.acked, e.lost = p.nextPN, 0, 0
	if few {
		return
	}
	if rate > lossExcessive || (rate > lossTolerated && p.queueing(p.srtt)) {
		e.cut = true
		p.lossFactor = max(p.lossFactor*0.7, lossFactorMin)
		p.updateCwnd(now, 0)
	}
}
