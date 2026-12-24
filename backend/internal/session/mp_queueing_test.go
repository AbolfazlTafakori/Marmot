package session

import (
	"testing"
	"time"
)

func TestTCPLaneSearchesAgain(t *testing.T) {
	const rtt = 80 * time.Millisecond
	l := &tcpLane{count: nil}
	now := time.Now()
	searches := 0
	run := func(d time.Duration, rate float64, busy, queue bool) {
		for end := now.Add(d); now.Before(end); now = now.Add(10 * time.Millisecond) {
			if l.searching { // the kernel settles after a while
				searches++
				l.searching = false
			}
			l.revive(now, rate, rtt, busy, queue)
		}
	}
	run(5*time.Second, 1e6, false, false)
	run(5*time.Second, 1e6, true, true)
	if searches != 0 {
		t.Fatal("an idle or a full lane was restarted")
	}
	run(time.Second, 1e6, true, false)
	if searches != 1 {
		t.Fatalf("%d searches by a lane that is held back", searches)
	}
	// Retransmissions put a search off.
	l.againAt = time.Time{}
	for range 100 {
		l.resent++
		run(100*time.Millisecond, 1e6, true, false)
	}
	if searches != 1 {
		t.Fatal("a lane was restarted while it lost segments")
	}
	run(time.Minute, 1e6, true, false)
	if searches > 7 {
		t.Fatalf("%d searches although none found anything", searches)
	}
}
