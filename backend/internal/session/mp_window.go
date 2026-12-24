package session

import "time"

// Receive windows start small and follow the path (ADR-0024): a window that
// is used up faster than a round trip or two is what limits the transfer, so
// it doubles. A fixed 2 MiB stream window held one download to about
// 100 Mbit/s at 80 ms.
const (
	maxStreamWindow  = 16 << 20
	maxSessionWindow = 64 << 20
	// maxWindowExtra bounds what all streams of a session may hold beyond
	// streamWindow each, on either side.
	maxWindowExtra = 64 << 20
)

// autoWindow is the size of one receive window and when it was last moved.
type autoWindow struct {
	size  uint64
	moved time.Time
}

// next returns the window to grant now that half of the current one is used:
// twice the size if that half lasted less than two round trips, at most hi.
func (w *autoWindow) next(now time.Time, rtt time.Duration, hi uint64) uint64 {
	quick := !w.moved.IsZero() && rtt > 0 && now.Sub(w.moved) < 2*rtt
	w.moved = now
	if quick && w.size < hi {
		return min(2*w.size, hi)
	}
	return w.size
}

// windowRTTLocked is the round trip window updates are judged by: the
// largest among the healthy paths, since any of them may carry the stream.
func (s *MPSession) windowRTTLocked() time.Duration {
	var rtt time.Duration
	for _, p := range s.order {
		if p.healthy() {
			rtt = max(rtt, p.srtt)
		}
	}
	return rtt
}

// growStreamWindowLocked sizes st's receive window for the update being sent.
func (s *MPSession) growStreamWindowLocked(st *mpStream, now time.Time) {
	size := st.rwin.next(now, s.windowRTTLocked(), maxStreamWindow)
	if extra := size - st.rwin.size; extra > 0 && s.rwinExtra+extra <= maxWindowExtra {
		s.rwinExtra += extra
		st.rwin.size = size
		st.rbuf.max = int(size)
	}
}

// growSendBufferLocked lets st buffer as much as the peer's window takes, so
// that the larger window is really used.
func (s *MPSession) growSendBufferLocked(st *mpStream) {
	if st.sendMax <= st.ackBase {
		return
	}
	size := int(min(st.sendMax-st.ackBase, maxStreamWindow))
	extra := size - st.sbuf.max
	if extra <= 0 || s.swinExtra+uint64(extra) > maxWindowExtra {
		return
	}
	s.swinExtra += uint64(extra)
	st.sbuf.max = size
	signal(st.writable)
}

// releaseWindowsLocked returns what a finished stream held.
func (s *MPSession) releaseWindowsLocked(st *mpStream) {
	if st.rwin.size > streamWindow {
		s.rwinExtra -= st.rwin.size - streamWindow
		st.rwin.size = streamWindow
	}
	if st.sbuf != nil && st.sbuf.max > streamWindow {
		s.swinExtra -= uint64(st.sbuf.max - streamWindow)
		st.sbuf.max = streamWindow
	}
}
