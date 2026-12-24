package forwarder

import (
	"context"
	"hash/fnv"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"
)

const (
	// targetHold is how long a server that refused a connection is tried
	// last.
	targetHold = 10 * time.Second
	// targetPatience bounds each server but the last, so that a dead one
	// does not use up the time the user's side waits for an answer.
	targetPatience = 1500 * time.Millisecond
)

// targetHealth remembers which servers failed lately. Users' own connections
// are the health check.
type targetHealth struct {
	mu   sync.Mutex
	down map[string]time.Time // until when
}

// order returns targets in the order to try them for client. Each user has
// an order of its own (rendezvous hashing), so users spread evenly, stay on
// one server, and only those of a failed server move.
func (t *targetHealth) order(targets []string, client netip.Addr) []string {
	type ranked struct {
		target string
		held   bool
		weight uint64
	}
	now := time.Now()
	addr := client.Unmap().AsSlice()
	list := make([]ranked, len(targets))
	t.mu.Lock()
	for i, target := range targets {
		h := fnv.New64a()
		_, _ = h.Write(addr)
		_, _ = h.Write([]byte(target))
		x := h.Sum64() // FNV leaves its last bytes in the low bits: mix them
		x ^= x >> 33
		x *= 0xff51afd7ed558ccd
		x ^= x >> 33
		list[i] = ranked{target, now.Before(t.down[target]), x}
	}
	t.mu.Unlock()
	slices.SortFunc(list, func(a, b ranked) int {
		switch {
		case a.held != b.held:
			if a.held {
				return 1
			}
			return -1
		case a.weight > b.weight:
			return -1
		case a.weight < b.weight:
			return 1
		}
		return 0
	})
	out := make([]string, len(list))
	for i := range list {
		out[i] = list[i].target
	}
	return out
}

func (t *targetHealth) report(target string, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if ok {
		delete(t.down, target)
		return
	}
	if t.down == nil {
		t.down = make(map[string]time.Time)
	}
	t.down[target] = time.Now().Add(targetHold)
}

// dialTarget connects to the first server that accepts.
func (f *Forwarder) dialTarget(ctx context.Context, p *Policy, targets []string) (net.Conn, error) {
	var last error
	for i, target := range targets {
		d := net.Dialer{Timeout: p.dialTimeout()}
		if i < len(targets)-1 {
			d.Timeout = min(d.Timeout, targetPatience)
		}
		tuneTargetDialer(&d)
		c, err := d.DialContext(ctx, "tcp", target)
		if err == nil {
			if len(targets) > 1 {
				f.health.report(target, true)
			}
			return c, nil
		}
		last = err
		if ctx.Err() != nil {
			break
		}
		if len(targets) > 1 {
			f.health.report(target, false)
		}
	}
	return nil, last
}
