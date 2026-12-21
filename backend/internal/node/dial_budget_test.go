package node

import (
	"context"
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestDialBudgetResizeAndCancel(t *testing.T) {
	b := &dialBudget{limit: 1}
	if !b.try() || b.try() {
		t.Fatal("initial")
	}
	wait := func() {
		deadline := time.Now().Add(2 * time.Second)
		for {
			b.mu.Lock()
			n := b.wait.Len()
			b.mu.Unlock()
			if n == 1 {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("not queued")
			}
			runtime.Gosched()
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	granted := make(chan bool, 1)
	go func() { granted <- b.acquire(ctx) }()
	wait()
	b.resize(2)
	if !<-granted {
		t.Fatal("did not grow")
	}
	b.resize(1)
	b.release()
	if b.try() {
		t.Fatal("shrink overcommitted")
	}
	go func() { granted <- b.acquire(ctx) }()
	wait()
	cancel()
	if <-granted {
		t.Fatal("cancelled admission")
	}
	b.release()
	if !b.try() {
		t.Fatal("permit leak")
	}
	b.release()
	if capacityFor(2, false) != 16 || capacityFor(4, false) != 32 || capacityFor(4, true) != 8 || capacityFor(256, false) != 256 {
		t.Fatal("unexpected CPU policy")
	}
}
func TestDialBudgetConcurrentChanges(t *testing.T) {
	b := &dialBudget{limit: 4}
	var wg sync.WaitGroup
	for i := range 400 {
		ctx, cancel := context.WithCancel(t.Context())
		wg.Go(func() {
			defer cancel()
			if b.acquire(ctx) {
				runtime.Gosched()
				b.release()
			}
		})
		if i%3 == 0 {
			cancel()
		}
		b.resize(1 + i%12)
	}
	wg.Wait()
	if b.used != 0 || b.wait.Len() != 0 {
		t.Fatal("lost permits")
	}
}
