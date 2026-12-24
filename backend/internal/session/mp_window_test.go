package session

import (
	"testing"
	"time"
)

func TestAutoWindow(t *testing.T) {
	const rtt = 80 * time.Millisecond
	now := time.Unix(1000, 0)
	w := autoWindow{size: streamWindow}
	step := func(d time.Duration) uint64 {
		now = now.Add(d)
		w.size = w.next(now, rtt, maxStreamWindow)
		return w.size
	}
	if got := step(0); got != streamWindow {
		t.Fatalf("the first update grew the window to %d", got)
	}
	if got := step(rtt); got != 2*streamWindow {
		t.Fatalf("window = %d after one round trip", got)
	}
	if got := step(3 * rtt); got != 2*streamWindow {
		t.Fatalf("a slow reader's window grew to %d", got)
	}
	for range 10 {
		step(rtt)
	}
	if w.size != maxStreamWindow {
		t.Fatalf("window = %d, want the ceiling", w.size)
	}
}

func TestWindowsAreReturned(t *testing.T) {
	s := &MPSession{rwinExtra: 6 * streamWindow, swinExtra: 2 * streamWindow}
	st := &mpStream{sbuf: newRing(2<<10, 3*streamWindow)}
	st.rwin.size = 7 * streamWindow
	for range 2 { // releasing twice must not underflow
		s.releaseWindowsLocked(st)
	}
	if s.rwinExtra != 0 || s.swinExtra != 0 {
		t.Fatalf("still charged %d and %d", s.rwinExtra, s.swinExtra)
	}
}
