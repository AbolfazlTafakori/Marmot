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
	if len(s.dgQ) != maxDgQueue || s.dgBytes != maxDgQueue*64 || s.dgQ[0].data[0] != 1 {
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
