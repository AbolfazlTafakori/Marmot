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
// A TCP lane takes part with the round trip its kernel measures (tcpLane).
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
	p.tcp.update(now)
	q, rtt := &p.queue, p.pathRTT()
	if now.Sub(q.seenAt) > queueStale {
		q.low, q.lowBefore, q.lowAt = rtt, rtt, now
		q.yieldAt = time.Time{}
	} else if now.Sub(q.lowAt) >= p.srtt/2 {
		q.low, q.lowBefore, q.lowAt = rtt, q.low, now
	}
	q.seenAt = now
	q.low = min(q.low, rtt)
	q.base = min(q.base, rtt)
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

// tcpLane reads the round trip of a lane that is one TCP socket from the
// kernel. An ordered lane waits for retransmissions: its own round trip grows
// on a lossy path as if there were a queue, and yielding to that would starve
// it.
type tcpLane struct {
	count  *transport.TCPCounter
	readAt time.Time
	rtt    time.Duration

	// searching: the kernel's BBR has not found the path's rate yet. It
	// sends at almost three times the rate it knows until it has, and it
	// only learns while it always has something to send.
	searching bool

	sent, resent uint32 // segments so far

	// A settled lane that has work but causes no queue may be slower than
	// its path: then the kernel is told to search again.
	starvedAt time.Time     // since when it looks so, zero if it does not
	resentAt  uint32        // resent then
	againAt   time.Time     // not before this
	wait      time.Duration // doubles while searching finds nothing new
	before    float64       // rate when the last search began, 0 if judged
}

const (
	starvedRounds = 6
	againFirst    = 2 * time.Second
	againMost     = 2 * time.Minute
	againWorth    = 1.3 // a search must have found this much more
)

// revive restarts the kernel's search if the lane is held back by what the
// kernel believes. busy says whether the session would send more.
func (l *tcpLane) revive(now time.Time, rate float64, rtt time.Duration, busy, queue bool) {
	if l.before > 0 {
		// The search is over. Was it worth it?
		if rate >= againWorth*l.before {
			l.wait = 0
		} else {
			l.wait = min(2*max(l.wait, againFirst), againMost)
		}
		l.before, l.againAt = 0, now.Add(max(l.wait, againFirst))
	}
	if !busy || queue || now.Before(l.againAt) {
		l.starvedAt = time.Time{}
		return
	}
	// Not on a lossy path. While segments are being sent again the detour
	// over reno cuts the window to almost nothing.
	if l.starvedAt.IsZero() || l.resent != l.resentAt {
		l.starvedAt, l.resentAt = now, l.resent
		return
	}
	if now.Sub(l.starvedAt) < max(starvedRounds*rtt, 300*time.Millisecond) {
		return
	}
	l.starvedAt, l.before, l.searching = time.Time{}, rate, true
	if l.count != nil {
		l.count.SearchAgain()
	}
}

const (
	tcpReadEvery = 5 * time.Millisecond
	searchQueue  = 2 // queue a searching lane may cause, in queueAims
)

func (l *tcpLane) update(now time.Time) {
	if l.count == nil || now.Sub(l.readAt) < tcpReadEvery {
		return
	}
	l.readAt = now
	if st, ok := l.count.Read(); ok {
		l.rtt, l.searching = st.RTT, st.Searching
		l.sent, l.resent = st.Sent, st.Resent
	}
}

// pathRTT is the latest round trip that says something about the queue.
func (p *mpPath) pathRTT() time.Duration {
	if p.tcp.rtt > 0 {
		return p.tcp.rtt
	}
	return p.latestRTT
}
