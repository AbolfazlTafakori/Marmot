package session

import "time"

// routeQuality is the packet loss of a session over all of its paths, as the
// choice between exits needs it. A path that loses much is soon replaced, and
// its successor starts with a clean record: judged by paths, a bad route would
// always look new.
type routeQuality struct {
	arrived, lost uint64 // since the last sample
	loss          float64
}

const (
	qualitySample = 20  // packets one sample needs
	qualityWeight = 0.4 // of the newest sample
)

// pathTally is what a path adds to it, with the counters at the last look.
type pathTally struct {
	acked, lost  uint64 // of our packets that ask for an answer
	recv, span   uint64
	sent, resent uint32 // TCP segments
}

// sampleQualityLocked folds in the last second.
func (s *MPSession) sampleQualityLocked(now time.Time) {
	q := &s.quality
	for _, p := range s.paths {
		t := &p.tally
		q.arrived, q.lost = q.arrived+t.acked, q.lost+t.lost
		t.acked, t.lost = 0, 0
		// Packet numbers of the peer that never came: its loss.
		if span, recv := p.recvSpan(), p.pktsRecv; p.datagram && span >= t.span && recv >= t.recv {
			came := min(recv-t.recv, span-t.span)
			q.arrived, q.lost = q.arrived+came, q.lost+(span-t.span-came)
			t.span, t.recv = span, recv
		}
		p.tcp.update(now)
		if sent, resent := p.tcp.sent-t.sent, p.tcp.resent-t.resent; sent > 0 {
			q.arrived, q.lost = q.arrived+uint64(sent-min(sent, resent)), q.lost+uint64(resent)
			t.sent, t.resent = p.tcp.sent, p.tcp.resent
		}
	}
	if n := q.arrived + q.lost; n >= qualitySample {
		q.loss += (float64(q.lost)/float64(n) - q.loss) * qualityWeight
		q.arrived, q.lost = 0, 0
	}
}

// RouteLoss is the smoothed packet loss of the session, 0 to 1.
func (s *MPSession) RouteLoss() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.quality.loss
}
