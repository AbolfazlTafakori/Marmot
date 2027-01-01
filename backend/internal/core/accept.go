package core

import (
	"context"
	"time"
)

// Retry delays of an accept loop whose listener keeps failing.
const (
	acceptRetryMin = 5 * time.Millisecond
	acceptRetryMax = time.Second
)

// AcceptBackoff paces an accept loop after a failed Accept. Some failures,
// such as running out of file descriptors, repeat at once: retrying without a
// pause burns a CPU and floods the log. The zero value is ready to use.
type AcceptBackoff struct{ delay time.Duration }

// Wait pauses before the next Accept, longer after each failure in a row. It
// reports false if ctx ended meanwhile.
func (b *AcceptBackoff) Wait(ctx context.Context) bool {
	b.delay = min(max(2*b.delay, acceptRetryMin), acceptRetryMax)
	t := time.NewTimer(b.delay)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// Reset is called after an Accept that succeeded.
func (b *AcceptBackoff) Reset() { b.delay = 0 }
