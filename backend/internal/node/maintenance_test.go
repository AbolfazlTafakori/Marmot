package node

import (
	"testing"
	"time"

	"marmot/internal/core"
)

type occupiedSession struct {
	*fakePeerSession
	count int
}

func (s *occupiedSession) TunnelID() core.NodeID { return "" }
func (s *occupiedSession) NumStreams() int       { return s.count }
func TestMaintenanceDoesNotInterruptFlows(t *testing.T) {
	s := &occupiedSession{&fakePeerSession{peer: "peer", done: make(chan struct{})}, 1}
	n := newRoutingTestNode(map[core.NodeID]*peerLink{"peer": linkWithSession(s)}, nil, 1)
	if n.HoldIfIdle() {
		t.Fatal("active stream overlooked")
	}
	s.count = 0
	if !n.admit() {
		t.Fatal("traffic still blocked")
	}
	if n.HoldIfIdle() {
		t.Fatal("in-flight OPEN overlooked")
	}
	n.admission.RUnlock()
	if !n.holdIfIdle(25*time.Millisecond) || n.admit() || n.HoldIfIdle() {
		t.Fatal("nonexclusive reservation")
	}
	deadline := time.Now().Add(time.Second)
	for !n.admit() {
		if time.Now().After(deadline) {
			t.Fatal("orphaned reservation")
		}
		time.Sleep(time.Millisecond)
	}
	n.admission.RUnlock()
}
