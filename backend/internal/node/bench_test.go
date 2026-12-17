package node

import (
	"testing"

	"marmot/internal/core"
	"marmot/internal/scheduler"
)

func BenchmarkPeerTotalBytes(b *testing.B) {
	n := &Node{
		links:   map[core.NodeID]*peerLink{},
		weights: map[core.NodeID]int{"peer-1": 5},
		closed:  map[core.NodeID]byteTotals{"peer-1": {sent: 1024, recv: 2048}},
		picker:  scheduler.New(),
		running: true,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = n.peerTotalBytes("peer-1")
	}
}

func BenchmarkPeerQuotaO1(b *testing.B) {
	qc := core.NewQuotaCounter(1 << 40)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		l, ok := qc.Reserve(1024)
		if !ok {
			b.Fatal("unexpected quota reject")
		}
		l.Commit(1024)
	}
}
