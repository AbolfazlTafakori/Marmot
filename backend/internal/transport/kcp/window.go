package kcp

import (
	"sync"
	"sync/atomic"
	"time"

	wire "github.com/xtaci/kcp-go/v5"
)

const (
	mss          = 1200 - wire.IKCP_OVERHEAD
	startWindow  = 128 // packets
	minWindow    = 32
	maxWindow    = 16384 // 19 MB: 1 Gbit/s over 150 ms
	openReceive  = 64 << 10
	minRTTMemory = 10 * time.Second
	queueTarget  = 15 * time.Millisecond // the queue kept so that the path never runs dry
)

// conn sizes KCP's send window to what the path holds. The window grows
// while it is the limit and the round trip stays near its minimum, and
// shrinks when a queue builds up, so that a fast sender neither starves nor
// adds seconds of ping. Loss alone does not shrink it: on the routes KCP is
// for, loss is mostly not congestion.
type conn struct {
	*wire.UDPSession
	read    int // bytes until the receive window opens
	wide    bool
	mu      sync.Mutex // guards what follows; Write may be called concurrently
	window  int
	waited  time.Duration // in Write since the last adjustment
	last    time.Time
	low     windowMin
	steady  bool         // the path's size was found
	current atomic.Int32 // window, for tests
}

func newConn(s *wire.UDPSession) *conn {
	c := &conn{UDPSession: s, window: startWindow, last: time.Now()}
	s.SetWindowSize(startWindow, startWindow)
	c.current.Store(startWindow)
	return c
}

func (c *conn) set(n int) {
	c.window = n
	c.current.Store(int32(n)) //nolint:gosec // at most maxWindow
	c.SetWindowSize(n, 0)     // 0 keeps the receive side
}

// Read opens the receive window once the peer has sent enough to have passed
// the handshake; before that a stranger cannot make us buffer much.
func (c *conn) Read(b []byte) (int, error) {
	n, err := c.UDPSession.Read(b)
	if !c.wide {
		if c.read += n; c.read >= openReceive {
			c.wide = true
			c.SetWindowSize(0, maxWindow)
		}
	}
	return n, err
}

// Write implements net.Conn.
func (c *conn) Write(b []byte) (int, error) {
	start := time.Now()
	n, err := c.UDPSession.Write(b)
	now := time.Now()
	c.mu.Lock()
	c.waited += now.Sub(start)
	c.adjust(now)
	c.mu.Unlock()
	return n, err
}

func (c *conn) adjust(now time.Time) {
	rtt := time.Duration(c.GetSRTT()) * time.Millisecond
	// A change shows after one round trip and its effect fills the average
	// during the next, so steer every second one once the size is known.
	every := max(rtt, 20*time.Millisecond)
	if c.steady {
		every *= 2
	}
	since := now.Sub(c.last)
	if rtt <= 0 || since < every {
		return
	}
	base := c.low.add(now, rtt)
	// The window is the limit if writers wait for it. Counting bytes would
	// miss that: one lost packet holds the window until it is repeated.
	full := c.waited > since/8
	c.waited, c.last = 0, now
	target := base + queueTarget
	// When a repeated packet frees the window, most of it is sent at once;
	// spread that, or the burst looks like loss and is sent again.
	defer func() { c.SetRateLimit(uint32(min(4e9, 1.2*float64(c.window*1200)/rtt.Seconds()))) }()
	switch {
	case rtt > target+queueTarget:
		c.steady = true
		c.set(max(minWindow, int(float64(c.window)*max(0.6, float64(target)/float64(rtt)))))
	case !full:
	case !c.steady:
		c.set(min(maxWindow, c.window*3/2))
	default:
		// Vegas: approach the target queue, faster from further away.
		step := min(0.12, max(-0.1, float64(target-rtt)/float64(base)))
		c.set(min(maxWindow, max(minWindow, c.window+int(float64(c.window)*step))))
	}
}

// windowMin is the smallest value of the last one to two memories.
type windowMin struct {
	cur, prev time.Duration
	since     time.Time
}

func (w *windowMin) add(now time.Time, v time.Duration) time.Duration {
	if now.Sub(w.since) > minRTTMemory {
		w.prev, w.cur, w.since = w.cur, v, now
	}
	w.cur = min(w.cur, v)
	if w.prev > 0 {
		return min(w.cur, w.prev)
	}
	return w.cur
}
