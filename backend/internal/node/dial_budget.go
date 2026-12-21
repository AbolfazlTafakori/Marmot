package node

import (
	"container/list"
	"context"
	"runtime"
	"sync"

	"marmot/internal/telemetry"
)

// DialCapacity scales independent connection work with the scheduler. Go
// balances runnable stream and lane goroutines across the current CPU set.
// A blocked network handshake must not serialize the remaining peers.
func DialCapacity() int { return capacityFor(runtime.GOMAXPROCS(0), telemetry.MemoryPressure()) }
func capacityFor(cpu int, pressure bool) int {
	n := min(256, max(8, 8*cpu))
	if pressure {
		return max(4, n/4)
	}
	return n
}

// A shrink never cancels admitted work. FIFO prevents fast retries or
// speculative path probes from starving peers waiting to reconnect.
type dialBudget struct {
	mu          sync.Mutex
	used, limit int
	wait        list.List
}

func (b *dialBudget) resize(n int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.limit = max(1, n)
	b.wake()
}
func (b *dialBudget) wake() {
	for b.used < b.limit && b.wait.Len() > 0 {
		ch := b.wait.Remove(b.wait.Front()).(chan struct{})
		b.used++
		close(ch)
	}
}

func (b *dialBudget) try() bool {
	if b == nil {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.used >= b.limit || b.wait.Len() != 0 {
		return false
	}
	b.used++
	return true
}
func (b *dialBudget) acquire(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	if b == nil {
		return true
	}
	b.mu.Lock()
	if b.used < b.limit && b.wait.Len() == 0 {
		b.used++
		b.mu.Unlock()
		return true
	}
	ch := make(chan struct{})
	elem := b.wait.PushBack(ch)
	b.mu.Unlock()
	select {
	case <-ch:
		if ctx.Err() == nil {
			return true
		}
		b.release()
	case <-ctx.Done():
		b.mu.Lock()
		select {
		case <-ch:
			b.used--
			b.wake()
		default:
			b.wait.Remove(elem)
		}
		b.mu.Unlock()
	}
	return false
}
func (b *dialBudget) release() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.used--
	b.wake()
}
