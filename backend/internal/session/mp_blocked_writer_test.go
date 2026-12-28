package session

import (
	"sync/atomic"
	"testing"
	"time"
)

// A QUIC connection whose peer vanished fills its congestion window and then
// blocks SendDatagram. If the packet the writer is stuck on is a REPAIR,
// nothing on the path awaits an acknowledgement, so only the blocked write
// itself shows that the path is gone. It must turn suspect after a probe
// timeout: while it looks healthy, bytes lost on the other path are kept for
// it and the stream stands still until the silence watchdog fires.
func TestBlockedDatagramWriterLosesTraffic(t *testing.T) {
	var frozen atomic.Bool
	release := make(chan struct{})
	n := 0
	a, b := newV2Datagram(t, 2, 0, 0, 0, func(c *dgConn) {
		n++
		if n != 3 { // the initiator's end of the second path
			return
		}
		c.impair = func(d []byte) {
			if frozen.Load() {
				<-release
				return
			}
			c.out <- append([]byte(nil), d...)
		}
	})
	defer close(release)
	echo(b)
	s := a.(*MPSession)
	if err := roundTrip(t, a, testHeader, 256<<10, 1); err != nil {
		t.Fatal(err)
	}
	var dead, live *mpPath
	idle := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, p := range s.paths {
			if p.meta.Remote == "10.1.0.1:443" {
				dead = p
			} else {
				live = p
			}
		}
		if dead == nil || live == nil || dead.elicitCount != 0 || dead.suspect || !dead.hasRTT {
			return false
		}
		frozen.Store(true)
		dead.repairQ = append(dead.repairQ, repairItem{group: 1, k: 1, m: 1, ix: 1, parity: make([]byte, 64)})
		signal(dead.wake)
		return true
	}
	waitFor(t, idle)
	blocked := time.Now()
	waitFor(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return dead.suspect
	})
	if d := time.Since(blocked); d > s.cfg.DeadAfter/2 {
		t.Fatalf("blocked path stayed healthy for %v", d)
	}
	// Loss on the live path must be repaired on the live path itself.
	s.mu.Lock()
	other := s.otherHealthyLocked(live)
	s.mu.Unlock()
	if other {
		t.Fatal("lost bytes still wait for the blocked path")
	}
	if err := roundTrip(t, a, testHeader, 256<<10, 2); err != nil {
		t.Fatal(err)
	}
}

// A write that returns before the probe timeout is ordinary backpressure.
func TestShortBlockedWriteIsBackpressure(t *testing.T) {
	now := time.Now()
	p := newMPPath(1, PathMeta{Transport: "quic"}, nil, true, 1200, now.Add(-time.Minute))
	p.hasRTT, p.srtt = true, 40*time.Millisecond
	if _, armed := p.ptoDeadline(); armed {
		t.Fatal("idle path armed a probe")
	}
	p.writeSince = now
	d, armed := p.ptoDeadline()
	if !armed || !d.Equal(now.Add(p.pto())) {
		t.Fatalf("probe at %v (armed %v), want one timeout after the write began", d.Sub(now), armed)
	}
	p.datagram = false // an ordered carrier blocks whenever its peer reads slowly
	if _, armed := p.ptoDeadline(); armed {
		t.Fatal("ordered path armed a probe without data in flight")
	}
}
