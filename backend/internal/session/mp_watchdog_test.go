package session

import (
	"testing"
	"time"
)

func TestWatchdogRechecksProgress(t *testing.T) {
	e := newV2(t, 1, false)
	s := e.a.(*MPSession)
	s.mu.Lock()
	p := s.order[0]
	// A reader processed the peer's ACK between the scan and retirement.
	p.lastRecv = time.Now()
	p.lastProgress = p.lastRecv
	s.mu.Unlock()
	s.pathFailed(p, errPathTimeout)
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.dead || s.paths[p.id] != p {
		t.Fatal("late timeout removed recovered path")
	}
}

func TestWatchdogPauseBudget(t *testing.T) {
	s := &MPSession{cfg: testConnConfig(Initiator)}
	now := time.Now()
	p := &mpPath{lastRecv: now.Add(-time.Second), wake: make(chan struct{}, 1)}
	if s.watchdogExpiredLocked(p, now, time.Second) || !p.needProbe {
		t.Fatal("missing bounded probe")
	}
	if !s.watchdogExpiredLocked(p, now.Add(time.Second), time.Second) {
		t.Fatal("pause budget renewed without progress")
	}
	p.lastRecv = now
	if s.watchdogExpiredLocked(p, now, time.Second) || !p.watchdogRetry.IsZero() {
		t.Fatal("recovery")
	}

	if s.watchdogExpiredLocked(p, now.Add(time.Second), timerTick) {
		t.Fatal("last path removed without probe")
	}
}

func TestResumeStaleOutage(t *testing.T) {
	s := &MPSession{cfg: ConnConfig{ResumeTimeout: time.Hour}}
	s.mu.Lock()
	s.armResumeLocked()
	old := s.resumeEpoch
	s.resumeTimer.Stop()
	s.resumeTimer = nil
	s.armResumeLocked()
	current := s.resumeTimer
	defer current.Stop()
	s.mu.Unlock()
	s.expireResume(old)
	if s.closed || s.resumeTimer != current {
		t.Fatal("old outage affected new timer")
	}
}

func TestWatchdogDelayedACK(t *testing.T) {
	s := &MPSession{cfg: testConnConfig(Initiator)}
	now := time.Now()
	p := &mpPath{lastRecv: now, lastProgress: now.Add(-time.Second), hasRTT: true, srtt: 50 * time.Millisecond, elicitCount: 33, wake: make(chan struct{}, 1)}
	if s.watchdogExpiredLocked(p, now, timerTick) || s.watchdogExpiredLocked(p, now.Add(90*time.Millisecond), timerTick) {
		t.Fatal("retired with delayed ACK")
	}
	if !s.watchdogExpiredLocked(p, now.Add(s.cfg.DeadAfter), timerTick) {
		t.Fatal("unbounded grace")
	}
	p.lastProgress = now
	if s.watchdogExpiredLocked(p, now, timerTick) {
		t.Fatal("acknowledgement ignored")
	}
}

func TestRotationRequiresProgress(t *testing.T) {
	old := &mpPath{id: 1, wake: make(chan struct{}, 1)}
	next := &mpPath{id: 2, rotatePending: true}
	s := &MPSession{paths: map[uint64]*mpPath{1: old, 2: next}, order: []*mpPath{old, next}}
	s.finishRotationLocked(next, time.Now())
	if old.draining {
		t.Fatal("handshake drained healthy path")
	}
	next.anyAcked = true
	next.dead = true
	s.finishRotationLocked(next, time.Now())
	if old.draining {
		t.Fatal("dead replacement drained healthy path")
	}
	next.dead = false
	s.finishRotationLocked(next, time.Now())
	if !old.draining || next.rotatePending {
		t.Fatal("rotation did not complete")
	}
}

func TestOrderedACKBurstBudget(t *testing.T) {
	now := time.Now()
	p := &mpPath{hasRTT: true, minRTT: 10 * time.Millisecond, lossFactor: 1, cwnd: initialCwnd}
	p.rates[0] = rateSample{at: now, rate: 1e10}
	p.updateCwnd(now, 4096)
	if p.cwnd != initialCwnd+4096 {
		t.Fatal(p.cwnd)
	}
	p.latestRTT = 200 * time.Millisecond
	p.updateCwnd(now, 4096)
	if p.cwnd != initialCwnd {
		t.Fatal(p.cwnd)
	}
}

func TestVIPCopyAcrossSmallerPackets(t *testing.T) {
	now := time.Now()
	st := &mpStream{id: 7, sbuf: newRing(256, 256)}
	st.sbuf.Write(make([]byte, 200))
	p := &mpPath{id: 2}
	s := &MPSession{streams: map[uint32]*mpStream{7: st}, order: []*mpPath{p}, dupQ: []dupItem{{origin: 1, sid: 7, n: 200, fin: true, at: now}}}
	total := 0
	for len(s.dupQ) > 0 {
		b, f := s.appendDupLocked(p, nil, nil, 64, now)
		if len(b) > 64 || len(f) != 1 || f[0].n == 0 || f[0].off != uint64(total) {
			t.Fatal("invalid duplicate fragment")
		}
		total += f[0].n
		if f[0].fin != (total == 200) {
			t.Fatal("wrong final offset")
		}
	}
	if total != 200 {
		t.Fatal(total)
	}
}

func TestConcurrentRotationsPreserveCapacityAfterLoss(t *testing.T) {
	old := &mpPath{id: 1, wake: make(chan struct{}, 1)}
	a := &mpPath{id: 2, rotatePending: true, rotateFloor: 2, anyAcked: true}
	b := &mpPath{id: 3, rotatePending: true, rotateFloor: 2, anyAcked: true}
	s := &MPSession{paths: map[uint64]*mpPath{1: old, 2: a, 3: b}, order: []*mpPath{old, a, b}}
	s.finishRotationLocked(a, time.Now())
	if old.draining || s.establishedCountLocked() != 2 {
		t.Fatal("retired extra path following concurrent loss")
	}
	s.finishRotationLocked(b, time.Now())
	if s.establishedCountLocked() != 2 {
		t.Fatal("rotation changed target capacity")
	}
}

func TestRescueBeforeRetirement(t *testing.T) {
	now := time.Now()
	p := &mpPath{lastProgress: now, elicitCount: 1, sent: []*sentPacket{{at: now, ackEliciting: true}}}
	backup := &mpPath{cwnd: 1024}
	s := &MPSession{cfg: testConnConfig(Initiator), order: []*mpPath{p, backup}}
	if d, ok := s.probeDeadlineLocked(p); !ok || d.Sub(now) != s.cfg.DeadAfter/2 {
		t.Fatal(d, ok)
	}
	backup.suspect = true
	natural, _ := p.ptoDeadline()
	if d, _ := s.probeDeadlineLocked(p); !d.Equal(natural) {
		t.Fatal("no viable backup")
	}
	backup.suspect = false
	p.ptoCount = 1
	natural, _ = p.ptoDeadline()
	if d, _ := s.probeDeadlineLocked(p); !d.Equal(natural) {
		t.Fatal("lost backoff")
	}
}

func TestVIPReservedBeforeImmediateACK(t *testing.T) {
	now := time.Now()
	st := &mpStream{id: 7, sbuf: newRing(256, 256), vip: true, queued: true, sendMax: 256, writeOff: 6}
	st.sbuf.Write([]byte("marmot"))
	origin := &mpPath{id: 1}
	other := &mpPath{id: 2, cwnd: 100, wake: make(chan struct{}, 1)}
	s := &MPSession{sendMax: 256, streams: map[uint32]*mpStream{7: st}, vipQ: []*mpStream{st}, order: []*mpPath{origin, other}}
	s.appendNewLocked(origin, nil, nil, 64, now)
	if s.dupBytes != 6 {
		t.Fatal(s.dupBytes)
	}
	st.ackBase = 6
	st.sbuf.Discard(6)
	b, f := s.appendDupLocked(other, nil, nil, 64, now)
	if len(f) != 1 || len(b) < 6 || string(b[len(b)-6:]) != "marmot" || s.dupBytes != 0 {
		t.Fatal("lost reserved copy")
	}
}

func TestVIPReservationSplitAndExpiry(t *testing.T) {
	now := time.Now()
	st := &mpStream{id: 7, ackBase: 200}
	target := &mpPath{id: 2}
	payload := make([]byte, 200)
	for i := range payload {
		payload[i] = byte(i)
	}
	d := dupItem{sid: 7, origin: 1, n: 200, at: now, reserved: payload}
	s := &MPSession{order: []*mpPath{target}, streams: map[uint32]*mpStream{7: st}, dupBytes: 200, dupQ: []dupItem{d}}
	for total := 0; total < 200; {
		b, f := s.appendDupLocked(target, nil, nil, 64, now)
		if len(f) != 1 || f[0].n == 0 || f[0].off != uint64(total) {
			t.Fatal("missing range")
		}
		for _, v := range b[len(b)-f[0].n:] {
			if v != payload[total] {
				t.Fatal(total)
			}
			total++
		}
		if total < 200 && s.dupBytes != 200 {
			t.Fatal("released backing storage early")
		}
	}
	if s.dupBytes != 0 {
		t.Fatal(s.dupBytes)
	}
	s.dupQ = []dupItem{d}
	s.dupBytes = 200
	_, f := s.appendDupLocked(target, nil, nil, 64, now.Add(time.Second))
	if len(f) != 0 || s.dupBytes != 0 {
		t.Fatal("expired copy retained")
	}
}

func TestRotationPreservesHealthyPathWhenAnotherStalls(t *testing.T) {
	now := time.Now()
	healthy := &mpPath{id: 1, wake: make(chan struct{}, 1)}
	stalled := &mpPath{id: 2, wake: make(chan struct{}, 1), suspect: true}
	replacement := &mpPath{id: 3, rotatePending: true, rotateFloor: 2, anyAcked: true}
	s := &MPSession{paths: map[uint64]*mpPath{1: healthy, 2: stalled, 3: replacement}, order: []*mpPath{healthy, replacement, stalled}}
	s.finishRotationLocked(replacement, now)
	if healthy.draining || !stalled.draining || replacement.draining {
		t.Fatal("retired healthy capacity")
	}
}
