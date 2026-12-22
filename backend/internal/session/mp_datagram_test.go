package session

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"testing"
	"time"

	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
)

// TestV2DatagramFlow sends a UDP flow's payloads both ways (ADR-0019):
// small ones as DATAGRAM frames, a large one on the stream.
func TestV2DatagramFlow(t *testing.T) {
	caps := versionCaps[2] | crypto.CapDatagrams
	ts := startServer(t, map[core.NodeID]ed25519.PublicKey{"a": idA.PublicKey()}, 2)
	ts.caps = caps
	ts.acc.cfg.Caps = caps
	a, err := ts.dial(t, idA, "a")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b := ts.next(t)
	if a.Caps()&crypto.CapDatagrams == 0 {
		t.Fatal("datagrams not negotiated")
	}
	go func() { // echo, datagram by datagram
		st, _, err := b.AcceptStream(context.Background())
		if err != nil {
			return
		}
		_, _ = st.Write([]byte{frame.ReplyOK})
		buf := make([]byte, frame.MaxDatagram)
		scratch := make([]byte, 2+frame.MaxDatagram)
		for {
			n, err := ReadDatagram(st, buf)
			if err != nil {
				return
			}
			if err := WriteDatagram(st, scratch, buf[:n]); err != nil {
				return
			}
		}
	}()
	udp := testHeader
	udp.Proto = core.ProtoUDP
	st, err := a.OpenStream(context.Background(), udp)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	scratch := make([]byte, 2+frame.MaxDatagram)
	want := map[string]bool{}
	for i := range 100 {
		p := bytes.Repeat([]byte{byte(i)}, 1+i*10)
		want[string(p)] = true
		if err := WriteDatagram(st, scratch, p); err != nil {
			t.Fatal(err)
		}
	}
	big := bytes.Repeat([]byte{0xee}, 30000) // more than one packet: goes on the stream
	want[string(big)] = true
	if err := WriteDatagram(st, scratch, big); err != nil {
		t.Fatal(err)
	}
	_ = st.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, frame.MaxDatagram)
	for len(want) > 0 {
		n, err := ReadDatagram(st, buf)
		if err != nil {
			t.Fatalf("%d datagrams missing: %v", len(want), err)
		}
		delete(want, string(buf[:n]))
	}
	// The small ones went beside the stream: it carried the header, the
	// big payload and its echo, not 100 more.
	if w := a.Stats().SentOff; w > 31000+64 {
		t.Fatalf("stream carried %d bytes: small datagrams were framed on it", w)
	}
}

func TestDatagramQueueBudgetAndFairness(t *testing.T) {
	p := &mpPath{id: 1, maxBody: 1500}
	s := &MPSession{caps: crypto.CapDatagrams, paths: map[uint64]*mpPath{1: p}, streams: make(map[uint32]*mpStream)}
	s.reorderLocked()
	st := newMPStream(s, 1, true)
	st.sentOff, st.ackBase = 1, 1
	s.streams[1] = st
	s.sendQ = []*mpStream{st}
	for i := range maxDgQueue + 1 {
		if err := st.writeDatagram(nil, bytes.Repeat([]byte{byte(i)}, 64)); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.dgQ) != maxDgQueue || s.dgBytes != maxDgQueue*64 || s.dgAt(0).data[0] != 1 {
		t.Fatal("oldest payload eviction or accounting failed")
	}
	for s.dgPending.Load() {
		b, f := s.appendDatagramsLocked(nil, nil, 1024)
		if len(f) != 1 || len(b) > 768 {
			t.Fatal("no progress or no stream credit", len(b))
		}
	}
	if s.dgBytes != 0 || s.dgEvicted.Load() != 1 || s.dgSent != maxDgQueue {
		t.Fatal("stale byte count")
	}
	if err := st.writeDatagram(nil, make([]byte, 1000)); err != nil {
		t.Fatal(err)
	}
	if _, f := s.appendDatagramsLocked(nil, nil, 1024); len(f) != 1 {
		t.Fatal("full size datagram starved")
	}
	if s.dgBudget.Load() == 0 {
		t.Fatal("budget not cached")
	}
	s.paths[2] = &mpPath{id: 2, maxBody: 512}
	s.reorderLocked()
	if s.dgBudget.Load() != int32(s.dgBudgetLocked()) {
		t.Fatal("stale path limit")
	}
	if err := st.writeDatagram(nil, []byte{1}); err != nil || s.dgBudget.Load() >= 512 {
		t.Fatal("smaller path ignored", err)
	}
	if err := st.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if err := st.writeDatagram(nil, []byte{1}); err == nil {
		t.Fatal("accepted after FIN")
	}
}

func TestConcurrentDatagramProducersAndRotation(t *testing.T) {
	s := &MPSession{caps: crypto.CapDatagrams, paths: map[uint64]*mpPath{1: {id: 1, maxBody: 1500}}, streams: make(map[uint32]*mpStream)}
	s.reorderLocked()
	const writers, packets = 16, 1024
	done := make(chan error, writers)
	gate := make(chan struct{})
	for i := range writers {
		id := uint32(2*i + 1)
		st := newMPStream(s, id, true)
		st.sentOff, st.ackBase = 1, 1
		s.streams[id] = st
		go func() {
			<-gate
			var payload [64]byte
			for j := range packets {
				payload[0] = byte(j)
				if err := st.writeDatagram(nil, payload[:]); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
	}
	close(gate)
	for i := range 256 {
		s.mu.Lock()
		if i%2 == 0 {
			s.paths[2] = &mpPath{id: 2, maxBody: 512}
		} else {
			delete(s.paths, 2)
		}
		s.reorderLocked()
		s.appendDatagramsLocked(nil, nil, 500)
		s.mu.Unlock()
	}
	for range writers {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	for s.dgPending.Load() {
		s.appendDatagramsLocked(nil, nil, 1024)
	}
	if s.dgBytes != 0 || s.dgSent+s.dgEvicted.Load() != writers*packets {
		t.Fatal("unaccounted datagram", s.dgBytes, s.dgSent, s.dgEvicted.Load())
	}
}

func TestDatagramBudgetWithSuspectPaths(t *testing.T) {
	a, b := &mpPath{maxBody: 1500, suspect: true}, &mpPath{maxBody: 1000, suspect: true}
	s := &MPSession{order: []*mpPath{a, b}}
	if got := s.dgBudgetLocked(); got != 0 {
		t.Fatal(got)
	}
	a.suspect = false
	if got := s.dgBudgetLocked(); got != 1500-8-frame.DatagramFrameOverhead {
		t.Fatal(got)
	}
	a.draining = true
	b.dead = true
	if got := s.dgBudgetLocked(); got != 0 {
		t.Fatal(got)
	}
}

func TestDatagramRingWrapGrowthAndDeferredOpen(t *testing.T) {
	s := &MPSession{streams: map[uint32]*mpStream{1: {sentOff: 1, local: true}, 2: {sentOff: 1}}}
	for i := range 32 {
		s.dgPush(dgItem{sid: 2, data: []byte{byte(i)}})
	}
	s.dgAdvance(31)
	for i := range 32 {
		s.dgPush(dgItem{sid: 1, data: []byte{byte(i)}})
	}
	s.dgPending.Store(true)
	s.dgBytes = len(s.dgQ)
	for i := range len(s.dgQ) {
		if got := s.dgAt(i).data[0]; got != byte((i+31)%32) {
			t.Fatalf("wrapped item %d: %d", i, got)
		}
	}
	s.appendDatagramsLocked(nil, nil, 512)
	if s.dgSent != 1 || len(s.dgQ) != 32 || s.dgBytes != 32 {
		t.Fatal("lost deferred packets")
	}
	for i := range 32 {
		if s.dgAt(i).data[0] != byte(i) {
			t.Fatal("deferred order")
		}
	}
	s.streams[1].ackBase = 1
	s.appendDatagramsLocked(nil, nil, 512)
	if s.dgSent != 33 || s.dgBytes != 0 || s.dgPending.Load() {
		t.Fatal("incomplete drain")
	}
	for _, it := range s.dgQ[:cap(s.dgQ)] {
		if it.data != nil {
			t.Fatal("retained payload")
		}
	}
}

func BenchmarkDatagramQueueAtCapacity(b *testing.B) {
	for _, ring := range []bool{false, true} {
		name := "slice"
		if ring {
			name = "ring"
		}
		b.Run(name, func(b *testing.B) {
			s := &MPSession{dgQ: make([]dgItem, maxDgQueue)}
			it := dgItem{sid: 1, data: make([]byte, 64)}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if ring {
					s.dgAdvance(1)
					s.dgPush(it)
				} else {
					s.dgQ[0] = dgItem{}
					s.dgQ = append(s.dgQ[1:], it)
				}
			}
			if len(s.dgQ) != maxDgQueue {
				b.Fatal(len(s.dgQ))
			}
		})
	}
}

func TestDatagramNotificationRearmedAfterBlockedOpen(t *testing.T) {
	p := &mpPath{id: 1, maxBody: 1500, wake: make(chan struct{}, 4)}
	s := &MPSession{caps: crypto.CapDatagrams, paths: map[uint64]*mpPath{1: p}, streams: make(map[uint32]*mpStream)}
	s.reorderLocked()
	blocked := newMPStream(s, 1, true)
	ready := newMPStream(s, 3, true)
	s.streams[1], s.streams[3] = blocked, ready
	ready.sentOff, ready.ackBase = 1, 1
	for range 3 {
		if err := blocked.writeDatagram(nil, []byte("a")); err != nil {
			t.Fatal(err)
		}
	}
	if len(p.wake) != 1 {
		t.Fatal("redundant writer wakeups", len(p.wake))
	}
	<-p.wake
	if b, _ := s.appendDatagramsLocked(nil, nil, 512); len(b) != 0 {
		t.Fatal("premature send")
	}
	if err := ready.writeDatagram(nil, []byte("b")); err != nil {
		t.Fatal(err)
	}
	if len(p.wake) != 1 {
		t.Fatal("lost wakeup behind blocked OPEN")
	}
	s.appendDatagramsLocked(nil, nil, 512)
	if s.dgSent != 1 || len(s.dgQ) != 3 {
		t.Fatal("ready flow did not bypass blocked OPEN")
	}
	st, n := s.RoutingStats()
	if n != 2 || !st.Ready || len(st.Paths) != 1 {
		t.Fatal("invalid routing snapshot")
	}
}
