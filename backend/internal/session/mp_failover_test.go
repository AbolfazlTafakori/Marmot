package session

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"time"
)

func TestFailoverEvidence(t *testing.T) {
	now := time.Now()
	p := &mpPath{wake: make(chan struct{}, 1), hasRTT: true, srtt: 180 * time.Millisecond}
	s := &MPSession{cfg: ConnConfig{DeadAfter: 3 * time.Second}, brokenID: 42, brokenAt: now, paths: map[uint64]*mpPath{1: p}}
	if _, d := s.BeginFailoverCheck(43); d != 0 {
		t.Fatal("unrelated failure consumed")
	}
	since, d := s.BeginFailoverCheck(42)
	if d < 3*p.pto() || !p.needProbe {
		t.Fatal("did not allow time for lane recovery")
	}
	if _, d = s.BeginFailoverCheck(42); d != 0 {
		t.Fatal("duplicate failover")
	}
	if s.Stranded(since) {
		t.Fatal("healthy lane ignored")
	}
	p.suspect = true
	p.ptoCount = 1
	if s.Stranded(since) {
		t.Fatal("one miss is insufficient")
	}
	p.ptoCount = 2
	if s.Stranded(since.Add(-time.Millisecond)) {
		t.Fatal("unrelated deadline accepted")
	}
	if !s.Stranded(since) {
		t.Fatal("missing failure evidence")
	}
	p.lastRecv = since.Add(time.Millisecond)
	if s.EndIfStranded(since) {
		t.Fatal("ignored incoming traffic")
	}
	p.lastRecv = time.Time{}
	p.lastProgress = since.Add(time.Millisecond)
	if s.EndIfStranded(since) {
		t.Fatal("ignored ack progress")
	}
	delete(s.paths, 1)
	s.lastJoin = since.Add(time.Millisecond)
	if s.EndIfStranded(since) {
		t.Fatal("stale timer survived a join")
	}
}

func TestStandbyNeedsFreshAcknowledgement(t *testing.T) {
	now := time.Now()
	p := &mpPath{wake: make(chan struct{}, 1), anyAcked: true, lastProgress: now.Add(-time.Millisecond)}
	s := &MPSession{paths: map[uint64]*mpPath{1: p}}
	s.ProbeStandby()
	if !p.needProbe || s.StandbyConfirmed(now) {
		t.Fatal("stale ack counted")
	}
	p.lastProgress = now.Add(time.Millisecond)
	if !s.StandbyConfirmed(now) {
		t.Fatal("fresh ACK missed")
	}
	p.suspect = true
	if s.StandbyConfirmed(now) {
		t.Fatal("suspect standby accepted")
	}
}

func TestFailoverKeepsEstablishedStreamOnRemainingLane(t *testing.T) {
	e := newV2(t, 2, false)
	echo(e.b)
	s := e.a.(*MPSession)
	st, err := s.OpenStream(t.Context(), testHeader)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	transfer := func(b byte) {
		want := bytes.Repeat([]byte{b}, 16384)
		if _, err := st.Write(want); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(want))
		if _, err := io.ReadFull(st, got); err != nil || !bytes.Equal(got, want) {
			t.Fatal("stream interrupted", err)
		}
	}
	transfer(1)
	_ = e.faults[0].Close()
	waitFor(t, func() bool { return len(s.Stats().Paths) == 1 })
	since := beginTestFailure(t, s)
	if s.EndIfStranded(since) {
		t.Fatal("discarded live session")
	}
	transfer(2)
}

// newV2 constructs an unscoped session. Seed a scoped loss event after
// closing the socket so that these tests exercise the real shutdown path.
func beginTestFailure(t *testing.T, s *MPSession) time.Time {
	t.Helper()
	s.mu.Lock()
	s.brokenID, s.brokenAt = 42, time.Now()
	s.mu.Unlock()
	since, d := s.BeginFailoverCheck(42)
	if d == 0 {
		t.Fatal("loss event ignored")
	}
	return since
}

func TestFailoverReleasesStrandedReader(t *testing.T) {
	e := newV2(t, 1, false)
	echo(e.b)
	s := e.a.(*MPSession)
	st, err := s.OpenStream(t.Context(), testHeader)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if err = st.(*openedStream).AwaitReply(t.Context()); err != nil {
		t.Fatal(err)
	}
	_ = e.faults[0].Close()
	waitFor(t, func() bool { return len(s.Stats().Paths) == 0 })
	since := beginTestFailure(t, s)
	done := make(chan error, 1)
	go func() { _, err := st.Read(make([]byte, 1)); done <- err }()
	if !s.EndIfStranded(since) {
		t.Fatal("failed to release")
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrPeerUnavailable) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("reader still blocked")
	}
}

func TestRoutingStallOnlyWithOutstandingWork(t *testing.T) {
	now := time.Now()
	old := now.Add(-time.Second)
	p := mpPath{hasRTT: true, srtt: 10 * time.Millisecond, rttvar: time.Second, lastRecv: old, lastProgress: old}
	if !p.routingStall(now).IsZero() {
		t.Fatal("idle lane penalized")
	}
	sp := &sentPacket{at: now, ackEliciting: true}
	p.sent = []*sentPacket{sp}
	p.elicitCount = 1
	if !p.routingStall(now).IsZero() {
		t.Fatal("brand new packet counted as stalled")
	}
	sp.at = old
	if p.routingStall(now).IsZero() || p.suspect {
		t.Fatal("expected soft routing hint only")
	}
	p.srtt = 400 * time.Millisecond
	if !p.routingStall(now).IsZero() {
		t.Fatal("high RTT path penalized prematurely")
	}
	p.srtt = time.Millisecond
	p.lastRecv = now
	if !p.routingStall(now).IsZero() {
		t.Fatal("ignored recent inbound traffic")
	}
}

func TestFailoverRequiresTwoDatagramTransmissions(t *testing.T) {
	p := &mpPath{datagram: true, hasRTT: true, srtt: time.Millisecond, rttvar: time.Second, wake: make(chan struct{}, 1)}
	s := &MPSession{cfg: ConnConfig{DeadAfter: 3 * time.Second}, brokenID: 42, brokenAt: time.Now(), paths: map[uint64]*mpPath{1: p}}
	since, d := s.BeginFailoverCheck(42)
	if d != 350*time.Millisecond || s.RepeatFailoverProbe(since) {
		t.Fatal("old jitter or blocked first probe")
	}
	// The first send must precede the second probe on coarse clocks too.
	waitFor(t, func() bool { return time.Now().After(since) })
	p.lastElicit = time.Now()
	if s.RepeatFailoverProbe(since) {
		t.Fatal("queued packet counted before write")
	}
	p.flushedElicit = p.lastElicit
	if !s.RepeatFailoverProbe(since) || s.Stranded(since) {
		t.Fatal("missing second probe ignored")
	}
	p.flushedElicit = s.secondProbe.Add(time.Microsecond)
	if !s.Stranded(since) {
		t.Fatal("datagram silence not detected")
	}
	p.lastRecv = p.flushedElicit
	if s.Stranded(since) {
		t.Fatal("late recovery ignored")
	}
}
