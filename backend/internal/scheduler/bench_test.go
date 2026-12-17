package scheduler

import (
	"testing"
	"time"

	"marmot/internal/core"
)

func benchCandidates(n int) []Candidate {
	cands := make([]Candidate, n)
	for i := range cands {
		cands[i] = Candidate{
			Peer:    core.NodeID("peer-" + string(rune('a'+i%26))),
			Weight:  (i % 5) + 1,
			RTT:     time.Duration(10+i*3) * time.Millisecond,
			Relayed: i%4 == 3,
			Streams: i % 10,
		}
	}
	return cands
}

func BenchmarkOrderTunneled(b *testing.B) {
	p := New()
	cands := benchCandidates(12)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = p.Order(core.ClassTunneled, cands)
	}
}

func BenchmarkOrderVIP(b *testing.B) {
	p := New()
	cands := benchCandidates(12)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = p.Order(core.ClassVIP, cands)
	}
}
