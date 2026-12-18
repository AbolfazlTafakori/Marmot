package session

import (
	"testing"
	"time"
)

func TestDatagramCannotOvertakeOpeningStream(t *testing.T) {
	st := &mpStream{local: true, sentOff: 12}
	s := &MPSession{streams: map[uint32]*mpStream{7: st}, dgQ: []dgItem{{sid: 7, data: []byte("one")}}, dgBytes: 3}
	if b, _ := s.appendDatagramsLocked(nil, nil, 1200); len(b) != 0 || len(s.dgQ) != 1 || s.dgBytes != 3 {
		t.Fatal("unconfirmed datagram escaped or was discarded")
	}
	st.ackBase = 1
	if b, f := s.appendDatagramsLocked(nil, nil, 1200); len(b) == 0 || len(f) != 1 || len(s.dgQ) != 0 || s.dgBytes != 0 {
		t.Fatal("confirmed datagram did not drain once")
	}
}

func TestRetransmitAlternativeNeedsCapacity(t *testing.T) {
	a, b := &mpPath{id: 1, cwnd: 100}, &mpPath{id: 2, cwnd: 100, inflight: 100}
	s := &MPSession{order: []*mpPath{a, b}}
	if s.otherHealthyLocked(a) {
		t.Fatal("full alternate blocks retransmission")
	}
	b.inflight = 0
	if !s.otherHealthyLocked(a) {
		t.Fatal("available alternate ignored")
	}
	b.suspect = true
	if s.otherHealthyLocked(a) {
		t.Fatal("suspect alternate blocks retransmission")
	}
}

// Hold the peer before it can process CLOSE. Closing the retiring socket
// immediately can truncate a batch that was already being written back.
func TestRetireWaitsForPeerWriter(t *testing.T) {
	e := newV2(t, 2, false)
	a, b := e.a.(*MPSession), e.b.(*MPSession)
	a.mu.Lock()
	p := a.order[1]
	// Let the peer acknowledge any initial probe before we freeze it.
	// Otherwise the test blocks the very ACK needed to start retirement,
	// and ends up testing dead-peer detection instead of the close handshake.
	a.cfg.ProbeInterval = time.Minute
	a.mu.Unlock()
	waitFor(t, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return p.elicitCount == 0 && !p.needProbe
	})
	b.mu.Lock()
	func() {
		defer b.mu.Unlock()
		if !a.RetireSurplus(p.id, 1) {
			t.Fatal("retirement rejected")
		}
		waitFor(t, func() bool {
			a.mu.Lock()
			defer a.mu.Unlock()
			return p.retireSent || p.dead
		})
		select {
		case <-p.gone:
			t.Fatal("closed before peer could finish writing")
		case <-time.After(30 * time.Millisecond):
		}
	}()
	waitFor(t, func() bool { return len(a.Stats().Paths) == 1 && len(b.Stats().Paths) == 1 })
	echo(e.b)
	if err := roundTrip(t, a, testHeader, 65536, 17); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryRescuesDataSentDuringBackoff(t *testing.T) {
	a, b := &mpPath{id: 1, suspect: true}, &mpPath{id: 2}
	st := &mpStream{id: 7}
	s := &MPSession{order: []*mpPath{a, b}, streams: map[uint32]*mpStream{7: st}}
	sp := &sentPacket{ackEliciting: true, frames: []sentFrame{{kind: fkStream, sid: 7, n: 12}, {kind: fkDatagram, sid: 7}}}
	a.track(sp)
	s.recoverFallbackLocked(b)
	s.recoverFallbackLocked(b)
	if !sp.requeued || a.fallbackPending || len(s.retxQ) != 1 || !st.retx.contains(11) || st.retx.contains(12) || len(s.dgQ) != 0 {
		t.Fatal("recovery must rescue only outstanding reliable bytes once")
	}
}

func TestProbeBackoffNeverSpinsAtCap(t *testing.T) {
	now := time.Now()
	p := &mpPath{ptoCount: maxPTOBackoff + 1, lastPTO: now}
	p.track(&sentPacket{at: now.Add(-time.Minute), ackEliciting: true})
	if d, ok := p.ptoDeadline(); !ok || !d.After(now) {
		t.Fatal("expired probe timer reused")
	}
}
