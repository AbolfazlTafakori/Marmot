package core

import (
	"math"
	"sync"
	"sync/atomic"
	"testing"
)

func TestQuotaCounterConcurrentNoOvershoot(t *testing.T) {
	const limit uint64 = 16384
	q := NewQuotaCounter(limit)

	var totalCommitted atomic.Uint64
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 500 {
				l, ok := q.Reserve(256)
				if !ok {
					continue
				}
				// Half the time simulate a short write (128 of 256 bytes).
				l.Commit(128)
				// Double commit/release must be a safe no-op.
				l.Commit(0)
				l.Release()
				totalCommitted.Add(128)
			}
		}()
	}
	wg.Wait()

	if got := q.Used(); got > limit {
		t.Fatalf("quota overshoot: used=%d limit=%d", got, limit)
	}
	if got := q.Used(); got != totalCommitted.Load() {
		t.Fatalf("counter drift: used=%d committed=%d", got, totalCommitted.Load())
	}
	if totalCommitted.Load() != limit-128 {
		t.Fatalf("expected exact saturation at %d (256-byte reserve with 128 remaining), got %d", limit-128, totalCommitted.Load())
	}
	// ReserveUpTo must claim the final remaining 128 bytes cleanly without overshoot.
	l, allowed, ok := q.ReserveUpTo(256)
	if !ok || allowed != 128 {
		t.Fatalf("ReserveUpTo final remainder: ok=%v allowed=%d want 128", ok, allowed)
	}
	l.Commit(allowed)
	if q.Used() != limit {
		t.Fatalf("used=%d want exact limit %d", q.Used(), limit)
	}
}

func TestQuotaCounterOverflowAndDynamicLimit(t *testing.T) {
	q := NewQuotaCounter(0) // unlimited
	l, ok := q.Reserve(math.MaxUint64 - 10)
	if !ok {
		t.Fatal("initial reserve failed")
	}
	l.Commit(math.MaxUint64 - 10)

	if _, ok := q.Reserve(100); ok {
		t.Fatal("uint64 overflow reserve must fail")
	}

	// Dynamic SetLimit on live counter.
	q2 := NewQuotaCounter(1000)
	l2, ok := q2.Reserve(800)
	if !ok {
		t.Fatal("reserve 800 failed")
	}
	l2.Commit(800)
	if _, ok := q2.Reserve(300); ok {
		t.Fatal("should fail at limit 1000")
	}
	q2.SetLimit(2000)
	l3, ok := q2.Reserve(300)
	if !ok {
		t.Fatal("should succeed after raising limit to 2000")
	}
	l3.Commit(300)
	if q2.Used() != 1100 {
		t.Fatalf("used=%d want 1100", q2.Used())
	}
}

func TestQuotaCounterReserveHierarchyRollback(t *testing.T) {
	parent := NewQuotaCounter(1000)
	child := NewQuotaCounter(200)

	if _, ok := ReserveHierarchy([]*QuotaCounter{parent, child}, 300); ok {
		t.Fatal("hierarchy reserve must fail when child rejects")
	}
	if parent.Used() != 0 || child.Used() != 0 {
		t.Fatalf("rollback failed: parent=%d child=%d", parent.Used(), child.Used())
	}

	leases, ok := ReserveHierarchy([]*QuotaCounter{parent, child}, 150)
	if !ok || len(leases) != 2 {
		t.Fatalf("hierarchy reserve 150 failed: ok=%v len=%d", ok, len(leases))
	}
	for _, l := range leases {
		l.Commit(100)
	}
	if parent.Used() != 100 || child.Used() != 100 {
		t.Fatalf("expected 100/100, got parent=%d child=%d", parent.Used(), child.Used())
	}
}

func BenchmarkQuotaCounterReserveCommit(b *testing.B) {
	q := NewQuotaCounter(0)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		l, ok := q.Reserve(1024)
		if !ok {
			b.Fatal("unexpected reject")
		}
		l.Commit(1024)
	}
}

func TestChargeHierarchyExact(t *testing.T) {
	parent, child := NewQuotaCounter(0), NewQuotaCounter(10)
	path := []*QuotaCounter{parent, nil, parent, child}
	if !ChargeHierarchy(path, 10) || parent.Used() != 20 || child.Used() != 10 || !child.Exceeded() {
		t.Fatal("boundary accounting")
	}
	if ChargeHierarchy(path, 1) || parent.Used() != 20 || child.Used() != 10 {
		t.Fatal("failed rollback")
	}
	child.SetLimit(0)
	if ChargeHierarchy(path, math.MaxUint64) {
		t.Fatal("overflow accepted")
	}
	if n := testing.AllocsPerRun(1000, func() {
		if !ChargeHierarchy(path, 1) {
			t.Fatal("unlimited rejected")
		}
	}); n != 0 {
		t.Fatalf("allocations per payload: %v", n)
	}
}

func TestChargeHierarchyConcurrent(t *testing.T) {
	parent, child := NewQuotaCounter(0), NewQuotaCounter(1000)
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			for range 100 {
				ChargeHierarchy([]*QuotaCounter{parent, child}, 1)
			}
		})
	}
	wg.Wait()
	if parent.Used() != 1000 || child.Used() != 1000 {
		t.Fatalf("parent=%d child=%d", parent.Used(), child.Used())
	}
}
