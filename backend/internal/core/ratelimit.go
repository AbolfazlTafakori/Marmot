package core

import (
	"context"
	"sync"
	"time"
)

// RateLimiter is a thread-safe token-bucket byte rate limiter with zero
// external dependencies. A nil RateLimiter or one with Rate <= 0 imposes no
// limit.
type RateLimiter struct {
	mu     sync.Mutex
	rate   float64 // bytes per second
	burst  float64 // maximum bucket tokens
	tokens float64
	last   time.Time
}

// NewRateLimiter creates a limiter allowing rateBps bytes per second with a
// 250 ms burst (minimum 64 KiB so LargeBufSize writes never stall unnecessarily).
// Returns nil when rateBps <= 0.
func NewRateLimiter(rateBps int64) *RateLimiter {
	if rateBps <= 0 {
		return nil
	}
	r := float64(rateBps)
	burst := max(r*0.25, float64(LargeBufSize*2))
	return &RateLimiter{
		rate:   r,
		burst:  burst,
		tokens: burst,
		last:   time.Now(),
	}
}

// Rate returns the configured bytes-per-second cap, or 0 when unlimited.
func (l *RateLimiter) Rate() int64 {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return int64(l.rate)
}

// SetRate updates the byte-per-second cap in place. Passing <= 0 disables throttling.
func (l *RateLimiter) SetRate(rateBps int64) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if rateBps <= 0 {
		l.rate = 0
		return
	}
	r := float64(rateBps)
	burst := max(r*0.25, float64(LargeBufSize*2))
	l.rate = r
	l.burst = burst
	if l.tokens > burst {
		l.tokens = burst
	}
}

// Wait blocks until n bytes may pass or ctx ends.
func (l *RateLimiter) Wait(ctx context.Context, n int) error {
	if l == nil || n <= 0 {
		return nil
	}
	rem := float64(n)
	for rem > 0 {
		wait := l.reserveChunk(&rem)
		if wait <= 0 {
			continue
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
	return nil
}

// Allow takes n bytes from the bucket if they may pass right now. Datagram
// sockets shared by many senders use it: waiting there would delay every
// sender behind the one that is over its rate.
func (l *RateLimiter) Allow(n int) bool {
	if l == nil || n <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.rate <= 0 {
		return true
	}
	now := time.Now()
	if elapsed := now.Sub(l.last).Seconds(); elapsed > 0 {
		l.tokens = min(l.burst, l.tokens+elapsed*l.rate)
		l.last = now
	}
	if l.tokens < float64(n) {
		return false
	}
	l.tokens -= float64(n)
	return true
}

func (l *RateLimiter) reserveChunk(rem *float64) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.rate <= 0 {
		*rem = 0
		return 0
	}
	now := time.Now()
	if elapsed := now.Sub(l.last).Seconds(); elapsed > 0 {
		l.tokens = min(l.burst, l.tokens+elapsed*l.rate)
		l.last = now
	}
	chunk := min(*rem, l.burst)
	if l.tokens >= chunk {
		l.tokens -= chunk
		*rem -= chunk
		return 0
	}
	deficit := chunk - l.tokens
	l.tokens = 0
	*rem -= chunk
	waitSec := deficit / l.rate
	l.last = now.Add(time.Duration(waitSec * float64(time.Second)))
	return time.Duration(waitSec * float64(time.Second))
}
