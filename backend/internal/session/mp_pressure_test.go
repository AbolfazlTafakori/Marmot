package session

import (
	"testing"
	"time"

	"marmot/internal/frame"
)

func TestWatchdogInterval(t *testing.T) {
	cfg := ConnConfig{ProbeInterval: 500 * time.Millisecond, DeadAfter: 3 * time.Second}
	if got := watchdogInterval(cfg); got != 50*time.Millisecond {
		t.Fatal(got)
	}
	cfg.DeadAfter = 640 * time.Millisecond
	if got := watchdogInterval(cfg); got != 20*time.Millisecond {
		t.Fatal(got)
	}
	cfg.ProbeInterval = 10 * time.Millisecond
	if got := watchdogInterval(cfg); got != timerTick {
		t.Fatal(got)
	}
}

func TestOrderedProbeWaitsForUsableLane(t *testing.T) {
	for _, datagram := range []bool{false, true} {
		a := &mpPath{id: 1, suspect: true, datagram: datagram}
		b := &mpPath{id: 2, cwnd: 100, wake: make(chan struct{}, 1)}
		st := &mpStream{id: 7}
		s := &MPSession{order: []*mpPath{a, b}, streams: map[uint32]*mpStream{7: st}}
		sp := &sentPacket{ackEliciting: true, frames: []sentFrame{{kind: fkStream, sid: 7, n: 12}}}
		a.track(sp)
		b.nextPN = 1
		b.track(&sentPacket{pn: 0, size: 100, ackEliciting: true, at: time.Now()})
		s.rescueOnProbeLocked(a)
		if sp.requeued != datagram || a.fallbackPending == datagram {
			t.Fatal("wrong replay decision", datagram)
		}
		if err := s.onAckLocked(b, &frame.Frame{Ranges: []frame.AckRange{{Lo: 0, Hi: 0}}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		if !sp.requeued || len(s.retxQ) != 1 || !st.retx.contains(11) {
			t.Fatal("data not rescued")
		}
	}
}

func TestOrderedWatchdogLongLocalPause(t *testing.T) {
	now := time.Now()
	s := &MPSession{cfg: ConnConfig{DeadAfter: 3 * time.Second, ProbeInterval: 500 * time.Millisecond}}
	p := &mpPath{lastRecv: now.Add(-4 * time.Second), lastProgress: now.Add(-4 * time.Second), elicitCount: 2, anyAcked: true, wake: make(chan struct{}, 1)}
	s.order = []*mpPath{p}
	if s.watchdogExpiredLocked(p, now, 2*time.Second) || !p.needProbe {
		t.Fatal("probe missing")
	}
	if s.watchdogExpiredLocked(p, now.Add(2*time.Second), 2*time.Second) {
		t.Fatal("retired before bounded retry")
	}
	if !s.watchdogExpiredLocked(p, now.Add(3*time.Second), 2*time.Second) {
		t.Fatal("silent carrier retained")
	}
}

func TestManagedOrderedWindowAdaptsToQueue(t *testing.T) {
	now := time.Now()
	p := mpPath{meta: PathMeta{Transport: "managed-tcp"}, hasRTT: true, minRTT: 20 * time.Millisecond, latestRTT: 20 * time.Millisecond, lossFactor: 1}
	floor := p.windowFloor()
	if floor != 16<<10 {
		t.Fatal(floor)
	}
	p.cwnd = floor
	p.rates[0] = rateSample{at: now, rate: 100 << 20}
	p.updateCwnd(now, 4096)
	if p.cwnd != floor+4096 {
		t.Fatal("unbounded growth", p.cwnd)
	}
	p.latestRTT = time.Second
	p.updateCwnd(now, 8192)
	if p.cwnd != floor {
		t.Fatal("stale capacity prevented drain", p.cwnd)
	}
	p.datagram = true
	if p.windowFloor() != minCwnd {
		t.Fatal("datagram changed")
	}
	p.meta.Transport = "tcp"
	p.datagram = false
	if p.windowFloor() != minCwnd {
		t.Fatal("direct path changed")
	}
}
