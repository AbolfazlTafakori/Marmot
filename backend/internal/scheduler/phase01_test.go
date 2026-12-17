package scheduler

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"marmot/internal/core"
)

func TestPhase01ExcludesUnreadyDrainingDeniedOverCapZeroWeight(t *testing.T) {
	c := []Candidate{
		{Peer: "unready-direct", Weight: 100, RTT: time.Millisecond, Unready: true},
		{Peer: "draining", Weight: 100, RTT: time.Millisecond, Draining: true},
		{Peer: "denied", Weight: 100, RTT: time.Millisecond, Denied: true},
		{Peer: "overcap", Weight: 100, RTT: time.Millisecond, OverCap: true},
		{Peer: "zero-weight", Weight: 0, RTT: time.Millisecond},
		{Peer: "healthy-relay", Weight: 1, RTT: 50 * time.Millisecond, Relayed: true},
	}
	p := New()
	for _, class := range []core.Class{core.ClassTunneled, core.ClassVIP} {
		got := peers(p.Order(class, c), c)
		want := []core.NodeID{"healthy-relay"}
		if !slices.Equal(got, want) {
			t.Fatalf("%v: got %v, want %v", class, got, want)
		}
	}
}

func TestPhase01AllDrainingReturnsEmpty(t *testing.T) {
	c := []Candidate{
		{Peer: "a", Weight: 5, Draining: true},
		{Peer: "b", Weight: 5, Unready: true},
	}
	if got := New().Order(core.ClassTunneled, c); len(got) != 0 {
		t.Fatalf("expected empty order when all ineligible, got %v", got)
	}
}

func TestPhase01DeterministicTieBreak(t *testing.T) {
	c1 := []Candidate{
		{Peer: "peer-c", Weight: 5, RTT: 20 * time.Millisecond, Streams: 2},
		{Peer: "peer-a", Weight: 5, RTT: 20 * time.Millisecond, Streams: 2},
		{Peer: "peer-b", Weight: 5, RTT: 20 * time.Millisecond, Streams: 2},
	}
	c2 := []Candidate{c1[2], c1[0], c1[1]}

	wantVIP := []core.NodeID{"peer-a", "peer-b", "peer-c"}
	if got := peers(New().Order(core.ClassVIP, c1), c1); !slices.Equal(got, wantVIP) {
		t.Fatalf("VIP tie-break c1: got %v want %v", got, wantVIP)
	}
	if got := peers(New().Order(core.ClassVIP, c2), c2); !slices.Equal(got, wantVIP) {
		t.Fatalf("VIP tie-break c2: got %v want %v", got, wantVIP)
	}

	r1 := rand.New(rand.NewPCG(42, 99))
	r2 := rand.New(rand.NewPCG(42, 99))
	got1 := peers((&Picker{IntN: r1.IntN}).Order(core.ClassTunneled, c1), c1)
	got2 := peers((&Picker{IntN: r2.IntN}).Order(core.ClassTunneled, c2), c2)
	if !slices.Equal(got1, got2) {
		t.Fatalf("weighted order must be input-order invariant for equal seed: %v vs %v", got1, got2)
	}
}
