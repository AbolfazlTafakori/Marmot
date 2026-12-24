package steering

import (
	"net/netip"
	"sync"
	"sync/atomic"
)

// clientLimit counts the open connections and flows of each user address.
// Counting is always on, so a limit set later applies to what is open.
type clientLimit struct {
	limit atomic.Int64
	mu    sync.Mutex
	open  map[netip.Addr]int64
}

// SetMaxPerClient changes the limit for new connections; 0 = unlimited.
func (s *Steering) SetMaxPerClient(n int) { s.clients.limit.Store(int64(n)) }

// clientKey is what counts as one user: an IPv4 address or an IPv6 /64.
func clientKey(a netip.Addr) netip.Addr {
	a = a.Unmap()
	if a.Is4() {
		return a
	}
	p, err := a.WithZone("").Prefix(64)
	if err != nil {
		return a
	}
	return p.Addr()
}

func (c *clientLimit) acquire(a netip.Addr) bool {
	k := clientKey(a)
	c.mu.Lock()
	defer c.mu.Unlock()
	if limit := c.limit.Load(); limit > 0 && c.open[k] >= limit {
		return false
	}
	if c.open == nil {
		c.open = make(map[netip.Addr]int64)
	}
	c.open[k]++
	return true
}

func (c *clientLimit) release(a netip.Addr) {
	k := clientKey(a)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.open[k]--; c.open[k] <= 0 {
		delete(c.open, k)
	}
}
