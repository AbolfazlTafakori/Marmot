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

func TestOpenQueueBoundedAndPayloadDemoted(t *testing.T) {
	s := &MPSession{sendMax: 1 << 20}
	enqueue := func(id uint32, size, prefix int) *mpStream {
		st := &mpStream{id: id, sbuf: newRing(4096, 4096), sendMax: 4096, writeOff: uint64(size), openEnd: uint64(prefix)}
		st.sbuf.Write(make([]byte, size))
		s.queueSendLocked(st)
		return st
	}
	bulk := enqueue(1, 2048, 0)
	reply := enqueue(2, 1024, 1)
	for id := uint32(3); id <= 34; id++ {
		enqueue(id, 64, 64)
	}
	path := &mpPath{}
	b, fr := s.appendNewLocked(path, nil, nil, 1024, time.Now())
	if len(b) > 1024 || len(fr) < 2 || fr[0].sid != reply.id || reply.sentOff != 1 || bulk.sentOff < 740 || len(s.openQ) == 0 {
		t.Fatalf("reply=%d bulk=%d remaining=%d frames=%v", reply.sentOff, bulk.sentOff, len(s.openQ), fr)
	}
	for i := 0; i < 32 && (len(s.openQ) > 0 || len(s.sendQ) > 0); i++ {
		s.appendNewLocked(path, nil, nil, 1024, time.Now())
	}
	if len(s.openQ)+len(s.sendQ) != 0 || s.sentNew != 2048+1024+32*64 || reply.queued || bulk.queued || len(s.dupQ) != 0 {
		t.Fatalf("sent=%d remaining=%d", s.sentNew, len(s.openQ)+len(s.sendQ))
	}
}

func TestDatagramQueueAllocatedOnFirstArrival(t *testing.T) {
	s := &MPSession{streams: make(map[uint32]*mpStream)}
	st := newMPStream(s, 1, true)
	s.streams[1] = st
	if st.dg.in != nil || st.dg.pumpDone != nil {
		t.Fatal("allocated UDP state for an idle stream")
	}
	s.onDatagramLocked(&frame.Frame{StreamID: 1, Data: []byte("early")})
	st.dg.init()
	if len(st.dg.in) != 1 || string(<-st.dg.in) != "early" || cap(st.dg.in) != dgRecvQueue || st.dg.pumpDone == nil {
		t.Fatal("first datagram lost or queue replaced")
	}
}

func TestManagedProbeCoalescing(t *testing.T) {
	now := time.Now()
	s := MPSession{role: Responder, cfg: ConnConfig{ProbeInterval: 500 * time.Millisecond, DeadAfter: 3 * time.Second}}
	p := mpPath{meta: PathMeta{Transport: "managed-tcp"}, anyAcked: true, lastElicit: now, lastRecv: now.Add(400 * time.Millisecond)}
	if got := s.keepaliveAtLocked(&p).Sub(now); got != 1150*time.Millisecond {
		t.Fatal(got)
	}
	p.lastRecv = now.Add(1900 * time.Millisecond)
	if got := s.keepaliveAtLocked(&p).Sub(now); got != 2*time.Second {
		t.Fatal(got)
	}
	p.lastRecv = now.Add(-time.Second)
	if got := s.keepaliveAtLocked(&p).Sub(now); got != 500*time.Millisecond {
		t.Fatal(got)
	}
	p.lastRecv = now
	for _, change := range []func(*mpPath){
		func(q *mpPath) { q.anyAcked = false }, func(q *mpPath) { q.suspect = true }, func(q *mpPath) { q.datagram = true }, func(q *mpPath) { q.meta.Transport = "tcp" },
	} {
		q := p
		change(&q)
		if got := s.keepaliveAtLocked(&q).Sub(now); got != 500*time.Millisecond {
			t.Fatal(got)
		}
	}
	s.role = Initiator
	if got := s.keepaliveAtLocked(&p).Sub(now); got != 500*time.Millisecond {
		t.Fatal(got)
	}
}

func TestQUICDatagramFlightUnderPressure(t *testing.T) {
	now := time.Now()
	for _, transport := range []string{"quic", "quicv2"} {
		p := mpPath{meta: PathMeta{Transport: transport}, datagram: true, maxBody: 1100, hasRTT: true, minRTT: 5 * time.Millisecond, latestRTT: 5 * time.Millisecond, lossFactor: 1}
		floor := p.windowFloor()
		if floor != 24*p.maxBody {
			t.Fatal(floor)
		}
		p.cwnd = floor
		p.rates[0] = rateSample{at: now, rate: 100 << 20}
		p.updateCwnd(now, 1100)
		if p.cwnd != floor+1100 {
			t.Fatal("compressed ACK expanded flight", p.cwnd)
		}
		p.latestRTT = time.Second
		p.updateCwnd(now, 1100)
		if p.cwnd != floor {
			t.Fatal("failed to drain", p.cwnd)
		}
		p.datagram = false
		if p.windowFloor() != minCwnd {
			t.Fatal("QUIC stream fallback changed")
		}
		p.datagram = true
		p.meta.Transport = "udp"
		if p.windowFloor() != minCwnd {
			t.Fatal("raw UDP changed")
		}
	}
}
