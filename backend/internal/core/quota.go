package core

import (
	"sync"
	"sync/atomic"
)

// QuotaCounter is an atomic traffic counter with an optional
// hard byte cap (limit == 0 means unlimited). Callers reserve credit before I/O
// and commit actual bytes transferred (refunding unused credit) via QuotaLease,
// preventing concurrent overshoot and uint64 overflow.
type QuotaCounter struct {
	journal *creditJournal
	used    atomic.Uint64
	limit   atomic.Uint64
	hitCap  atomic.Bool
}

// NewQuotaCounter returns a QuotaCounter with the given byte limit (0 = unlimited).
func NewQuotaCounter(limit uint64) *QuotaCounter {
	q := &QuotaCounter{}
	q.limit.Store(limit)
	return q
}

// SetLimit updates the hard byte limit dynamically on live traffic (0 = unlimited).
func (q *QuotaCounter) SetLimit(limit uint64) {
	if q == nil {
		return
	}
	q.limit.Store(limit)
	if limit == 0 || q.used.Load() < limit {
		q.hitCap.Store(false)
	}
}

// Limit returns the current hard byte limit (0 = unlimited).
func (q *QuotaCounter) Limit() uint64 {
	if q == nil {
		return 0
	}
	return q.limit.Load()
}

// Used returns the cumulative bytes currently accounted (including in-flight reservations).
func (q *QuotaCounter) Used() uint64 {
	if q == nil {
		return 0
	}
	return q.used.Load()
}

// Exceeded reports whether a positive limit has been reached or rejected a reservation.
func (q *QuotaCounter) Exceeded() bool {
	if q == nil {
		return false
	}
	lim := q.limit.Load()
	return lim > 0 && (q.used.Load() >= lim || q.hitCap.Load())
}

// QuotaLease represents an atomic pre-I/O reservation on a QuotaCounter.
// Calling Commit or Release more than once is a safe no-op.
type QuotaLease struct {
	q        *QuotaCounter
	reserved uint64
	settled  atomic.Bool
}

// Reserved returns how many bytes were reserved by this lease.
func (l *QuotaLease) Reserved() uint64 {
	if l == nil {
		return 0
	}
	return l.reserved
}

// Commit finalizes the reservation with actual bytes transferred, refunding any
// unused portion (reserved - actual) back to the counter. Safe to call once;
// subsequent calls are ignored.
func (l *QuotaLease) Commit(actual uint64) {
	if l == nil || l.q == nil || l.reserved == 0 {
		return
	}
	if !l.settled.CompareAndSwap(false, true) {
		return
	}
	if actual >= l.reserved {
		return
	}
	l.q.refund(l.reserved - actual)
}

// Release refunds the entire reservation back to the counter. Safe to call
// multiple times; subsequent calls are ignored.
func (l *QuotaLease) Release() {
	l.Commit(0)
}

// Reserve atomically reserves exactly n bytes if doing so does not overflow
// uint64 or exceed a positive hard limit. A nil counter always succeeds.
func (q *QuotaCounter) Reserve(n uint64) (*QuotaLease, bool) {
	if q == nil || n == 0 {
		return &QuotaLease{q: q}, true
	}
	if !q.ChargeExact(n) {
		return nil, false
	}
	return &QuotaLease{q: q, reserved: n}, true
}

// ChargeExact is Reserve followed by a full Commit, without allocating a
// lease. Only use it when the byte count is already known (e.g. after Read).
func (q *QuotaCounter) ChargeExact(n uint64) bool {
	if q == nil || n == 0 {
		return true
	}
	for {
		cur := q.used.Load()
		next := cur + n
		if next < cur { // uint64 overflow
			return false
		}
		lim := q.limit.Load()
		if lim > 0 && next > lim {
			q.hitCap.Store(true)
			return false
		}
		if !q.cover(next, lim) {
			return false
		}
		if q.used.CompareAndSwap(cur, next) {
			return true
		}
	}
}

// ChargeHierarchy admits an already read payload at all scopes. Refund
// earlier counters in reverse order on rejection, including duplicate scopes.
func ChargeHierarchy(counters []*QuotaCounter, n uint64) bool {
	for i, c := range counters {
		if !c.ChargeExact(n) {
			for j := i - 1; j >= 0; j-- {
				counters[j].refund(n)
			}
			return false
		}
	}
	return true
}

// ReserveUpTo atomically reserves up to maxBytes (at least 1 byte when maxBytes > 0)
// without exceeding a positive hard limit. Useful for Read buffers so the final
// remaining bytes of a hard quota can still be read without overshoot.
func (q *QuotaCounter) ReserveUpTo(maxBytes uint64) (*QuotaLease, uint64, bool) {
	if q == nil || maxBytes == 0 {
		return &QuotaLease{q: q}, maxBytes, true
	}
	for {
		cur := q.used.Load()
		lim := q.limit.Load()
		want := maxBytes
		if lim > 0 {
			if cur >= lim {
				return nil, 0, false
			}
			if rem := lim - cur; want > rem {
				want = rem
			}
		}
		next := cur + want
		if next < cur {
			return nil, 0, false
		}
		if !q.cover(next, lim) {
			return nil, 0, false
		}
		if q.used.CompareAndSwap(cur, next) {
			return &QuotaLease{q: q, reserved: want}, want, true
		}
	}
}

// Charge atomically accounts n already-received bytes (for blocking Read paths
// that must not hoard remaining quota while idle). Returns true if within limit
// (or unlimited), or false if a positive limit has been reached/exceeded.
func (q *QuotaCounter) Charge(n uint64) bool {
	if q == nil || n == 0 {
		return true
	}
	for {
		cur := q.used.Load()
		next := cur + n
		if next < cur {
			q.hitCap.Store(true)
			return false
		}
		if !q.cover(next, q.limit.Load()) {
			return false
		}
		if q.used.CompareAndSwap(cur, next) {
			lim := q.limit.Load()
			if lim > 0 && next >= lim {
				q.hitCap.Store(true)
				return false
			}
			return true
		}
	}
}

// Remaining returns how many bytes remain before a positive limit, or 0 if
// unlimited or already exhausted.
func (q *QuotaCounter) Remaining() (uint64, bool) {
	if q == nil {
		return 0, false
	}
	lim := q.limit.Load()
	if lim == 0 {
		return 0, false
	}
	used := q.used.Load()
	if used >= lim {
		return 0, true
	}
	return lim - used, true
}

func (q *QuotaCounter) refund(amount uint64) {
	if q == nil || amount == 0 {
		return
	}
	for {
		cur := q.used.Load()
		var next uint64
		if cur > amount {
			next = cur - amount
		}
		if q.used.CompareAndSwap(cur, next) {
			return
		}
	}
}

// ReserveHierarchy reserves n bytes across counters in their fixed slice order.
// If any counter rejects, all earlier reservations are rolled back immediately.
func ReserveHierarchy(counters []*QuotaCounter, n uint64) ([]*QuotaLease, bool) {
	leases := make([]*QuotaLease, 0, len(counters))
	for _, c := range counters {
		l, ok := c.Reserve(n)
		if !ok {
			for i := len(leases) - 1; i >= 0; i-- {
				leases[i].Release()
			}
			return nil, false
		}
		leases = append(leases, l)
	}
	return leases, true
}

// creditJournal checkpoints credit before admission. Only a new block needs
// storage I/O. Graceful shutdown returns unused credit after all streams stop.
type creditJournal struct {
	mu      sync.Mutex
	covered atomic.Uint64
	persist func(uint64, uint64) error
}

// NewJournaledQuota restores the last durable upper bound. The callback
// atomically moves the stored bound from the first value to the second.
func NewJournaledQuota(limit, used uint64, persist func(uint64, uint64) error) *QuotaCounter {
	q := NewQuotaCounter(limit)
	q.used.Store(used)
	q.journal = &creditJournal{persist: persist}
	q.journal.covered.Store(used)
	return q
}

func (q *QuotaCounter) cover(next, limit uint64) bool {
	j := q.journal
	if j == nil || limit == 0 || next <= j.covered.Load() {
		return true
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	prev := j.covered.Load()
	if next <= prev {
		return true
	}
	// Extra credit per extension is capped at 0.1% or 1 MiB. A crash
	// also retains pending reservations and refunds since the last peak.
	step := min(max(limit/1000, 1), 1<<20)
	upper := next
	if next < limit {
		upper += min(limit-next, step-1)
	}
	if err := j.persist(prev, upper); err != nil {
		return false
	}
	j.covered.Store(upper)
	return true
}

// Reset starts a new accounting period on live traffic. A payload charged at
// the same moment may count to either period.
func (q *QuotaCounter) Reset() error {
	if q == nil {
		return nil
	}
	if j := q.journal; j != nil {
		j.mu.Lock()
		defer j.mu.Unlock()
		if prev := j.covered.Load(); prev != 0 {
			if err := j.persist(prev, 0); err != nil {
				return err
			}
			j.covered.Store(0)
		}
	}
	q.used.Store(0)
	q.hitCap.Store(false)
	return nil
}

// SettleQuota must run only after all users of the counter have stopped.
func (q *QuotaCounter) SettleQuota() error {
	j := q.journal
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	prev, used := j.covered.Load(), q.Used()
	if prev == used || (prev == 0 && q.Limit() == 0) {
		return nil
	}
	if err := j.persist(prev, used); err != nil {
		return err
	}
	j.covered.Store(used)
	return nil
}
