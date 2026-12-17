package core

import (
	"context"
	"testing"
	"time"
)

func TestRateLimiterThrottlesAndCancels(t *testing.T) {
	if NewRateLimiter(0) != nil {
		t.Fatal("expected nil limiter for zero rate")
	}
	lim := NewRateLimiter(200_000) // 200 KB/s; burst = 64 KiB
	if lim.Rate() != 200_000 {
		t.Fatalf("rate = %d", lim.Rate())
	}

	start := time.Now()
	// Drain the 64 KiB burst plus ~40 KB extra -> must wait ~200 ms.
	if err := lim.Wait(context.Background(), 106_000); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 120*time.Millisecond {
		t.Fatalf("expected throttling wait >= 120ms, got %v", elapsed)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := lim.Wait(ctx, 200_000); err == nil {
		t.Fatal("expected context timeout while throttled")
	}

	lim.SetRate(0)
	if err := lim.Wait(context.Background(), 500_000); err != nil {
		t.Fatalf("disabled limiter returned error: %v", err)
	}
}
