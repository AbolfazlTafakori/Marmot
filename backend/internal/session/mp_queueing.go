package session

import (
	"time"

	"marmot/internal/transport"
)

// Delay control of the window (ADR-0027). The lanes of a session usually
// share one bottleneck. If each fills it for itself, their queues add up and
// every user feels them as ping. So a lane backs off while the round trip
// shows more than a small queue.
//
// That only works while the queue is ours. If backing off does not shorten
// the round trip, the route is longer than the shortest sample said, or
// another flow keeps the buffers full. Either way, yielding further would
// only give our share away: the lane takes the round trip it sees as its new
// base. The base falls again with the first shorter sample.
//
// A TCP lane takes part while its kernel retransmits little (tcpLane).
const (
	queueAimMin  = 10 * time.Millisecond
	yieldRounds  = 3        // round trips of yielding that must show an effect
	leastYielded = 16 << 10 // window a paced lane keeps in any case
	queueStale   = time.Second
	baseSlack    = 50 * time.Millisecond
)

type queueWatch struct {
	base   time.Duration // round trip without a queue of ours
	seenAt time.Time     // last sample

	// The least samples of this and the previous half round trip. One late
	// packet is not a queue; a queue delays all of them.
	low, lowBefore time.Duration
	lowAt          time.Time

	yieldAt  time.Time     // start of the round trip being watched, zero if not yielding
	yieldLow time.Duration // the delay then
	yielded  bool          // the window is down to the least
	inVain   int           // round trips in a row that yielding changed nothing
}

// baseRTT is the round trip the lane takes for an empty path.
func (p *mpPath) baseRTT() time.Duration { return max(p.minRTT, p.queue.base) }

// queueAim is the queueing delay a lane allows itself.
func (p *mpPath) queueAim() time.Duration { return max(p.baseRTT()/4, queueAimMin) }

// queued is the queueing delay all recent packets saw.
func (p *mpPath) queued() time.Duration {
	return max(min(p.queue.low, p.queue.lowBefore)-p.baseRTT(), 0)
}

// rebase takes rtt as the round trip of an empty path. Not without end: our
// own queue must never pass for distance.
func (p *mpPath) rebase(rtt time.Duration) { p.queue.base = min(rtt, 2*p.minRTT+baseSlack) }

// watchQueue follows a round trip sample.
func (p *mpPath) watchQueue(now time.Time) {
	q := &p.queue
	if now.Sub(q.seenAt) > queueStale {
		q.low, q.lowBefore, q.lowAt = p.latestRTT, p.latestRTT, now
		q.yieldAt = time.Time{}
	} else if now.Sub(q.lowAt) >= p.srtt/2 {
		q.low, q.lowBefore, q.lowAt = p.latestRTT, q.low, now
	}
	q.seenAt = now
	q.low = min(q.low, p.latestRTT)
	q.base = min(q.base, p.latestRTT)
	low := min(q.low, q.lowBefore)
	switch {
	case p.queued() <= p.queueAim():
		q.yieldAt, q.inVain = time.Time{}, 0
	case q.yieldAt.IsZero():
		q.yieldAt, q.yieldLow, q.inVain = now, low, 0
	case now.Sub(q.yieldAt) < p.srtt:
	default:
		// Shorter: yielding works. Longer: the queue is still being filled,
		// perhaps by our other lanes, which yield as well.
		// And only a lane that has given all it can may judge.
		if d := low - q.yieldLow; d < -low/16 || d > low/16 || !q.yielded {
			q.inVain = 0
		} else {
			q.inVain++
		}
		q.yieldAt, q.yieldLow = now, low
		if q.inVain < yieldRounds {
			break
		}
		p.rebase(low)
		q.yieldAt, q.inVain = time.Time{}, 0
	}
}

// measureRouteLocked keeps the minimum round trip of p. Lanes to one address
// share their queue, so one of them alone cannot see an empty path: they start
// to measure together, and a new lane begins with what the others know.
func (s *MPSession) measureRouteLocked(p *mpPath, sample time.Duration, sentAt, now time.Time, first bool) {
	probing := !p.probe.since.IsZero()
	if probing && p.probe.drained.IsZero() {
		p.probe.shared = false
		for _, q := range s.paths {
			if q != p && q.host == p.host && q.datagram == p.datagram && !q.probe.since.IsZero() && q.inflight > q.probeWindow()+2*q.maxBody {
				p.probe.shared = true
			}
		}
	}
	p.checkMinRTT(sample, sentAt, now)
	started := !probing && !p.probe.since.IsZero()
	if !first && !started {
		return
	}
	for _, q := range s.paths {
		if q == p || q.host != p.host || q.datagram != p.datagram || !q.hasRTT {
			continue
		}
		if first {
			p.minRTT = min(p.minRTT, q.minRTT)
		}
		if started && q.probe.since.IsZero() {
			q.probe.since, q.probe.drained = now, time.Time{}
			signal(q.wake)
		}
	}
}

// shareRouteLocked corrects what p thinks it can deliver while there is a
// queue. The lanes to one address then deliver together exactly what the
// route carries, but each remembers the best it did alone, and one with
// little to send would remember that for good.
func (s *MPSession) shareRouteLocked(p *mpPath, now time.Time) {
	m := &p.share
	if !p.pace || p.queued() <= p.queueAim() {
		m.at = time.Time{}
		return
	}
	var delivered int64
	believed := 0.0
	for _, q := range s.paths {
		if q.pace && q.host == p.host {
			delivered += q.delivered
			believed += q.pacer.rate()
		}
	}
	dt := now.Sub(m.at)
	if m.at.IsZero() {
		m.at, m.delivered = now, delivered
		return
	}
	if dt < p.srtt {
		return
	}
	carried := float64(delivered-m.delivered) / dt.Seconds()
	m.at, m.delivered = now, delivered
	if believed > shareSlack*carried {
		p.pacer.scale(max(carried/believed, 0.5))
	}
}

type routeShare struct {
	at        time.Time
	delivered int64 // by all lanes of the route
}

const shareSlack = 1.05

// yield limits a window target by the queueing delay. cwnd is the window
// now, acked what the acknowledgement being handled delivered.
func (p *mpPath) yield(target, cwnd, acked int, bdp float64) int {
	queue, aim := p.queued(), p.queueAim()
	p.queue.yielded = false
	switch {
	case queue > aim:
		least := max(leastYielded, 2*p.maxBody, int(bdp/2))
		if !p.datagram {
			// With less than the path holds the kernel's congestion control
			// finds too little to send, takes that for the path's rate, and
			// slows down as well.
			least = max(int(bdp), minCwnd)
		}
		// Start from what is really in flight: a window far above it could
		// shrink for long without any effect.
		w := min(target, max(least, min(cwnd, p.inflight+acked)-acked/4))
		p.queue.yielded = w <= least+least/4
		return w
	case queue > aim/2:
		return min(target, cwnd+acked/8)
	}
	return min(target, cwnd+acked)
}

// tcpLane follows the retransmissions of a lane that is one TCP socket. An
// ordered lane waits for them, so from above a lossy path looks like one with
// a long queue, and yielding to that would starve it.
type tcpLane struct {
	count        *transport.TCPCounter
	readAt       time.Time
	sent, resent uint32
	loss         float64 // smoothed share of segments sent again
	lossy        bool
}

const (
	tcpReadEvery = 200 * time.Millisecond
	tcpReadLeast = 50    // segments that say something about loss
	tcpLossyOn   = 0.007 // above what a full queue causes now and then
	tcpLossyOff  = 0.002
)

func (l *tcpLane) update(now time.Time) {
	if l.count == nil || now.Sub(l.readAt) < tcpReadEvery {
		return
	}
	l.readAt = now
	sent, resent, ok := l.count.Segments()
	if !ok {
		return
	}
	n, again := sent-l.sent, resent-l.resent
	if n < tcpReadLeast {
		return // keep counting
	}
	l.sent, l.resent = sent, resent
	l.loss += (min(float64(again)/float64(n), 0.1) - l.loss) / 4
	l.lossy = l.loss > tcpLossyOn || (l.lossy && l.loss > tcpLossyOff)
}
