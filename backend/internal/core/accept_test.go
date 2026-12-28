package core

import (
	"context"
	"testing"
	"time"
)

func TestAcceptBackoff(t *testing.T) {
	var b AcceptBackoff
	for _, want := range []time.Duration{5, 10, 20} {
		if !b.Wait(context.Background()) || b.delay != want*time.Millisecond {
			t.Fatal(b.delay)
		}
	}
	b.Reset()
	b.delay = acceptRetryMax
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if b.Wait(ctx) || b.delay != acceptRetryMax || time.Since(start) > 500*time.Millisecond {
		t.Fatal(b.delay, time.Since(start))
	}
}
