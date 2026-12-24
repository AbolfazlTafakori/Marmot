// Package entryfailover keeps a DNS name on an entry server that works. It
// runs on a node that all entries tunnel to, usually the exit abroad: when
// the entry the name points at is cut off, the name moves to the next one,
// and it moves back once the preferred entry has proved itself (ADR-0026).
package entryfailover

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"reflect"
	"strconv"
	"sync"
	"time"

	"marmot/internal/config"
	"marmot/internal/node"
)

const (
	checkEvery   = 2 * time.Second
	checkTimeout = 3 * time.Second
	retryAfter   = 15 * time.Second
	recheckEvery = 5 * time.Minute // someone may edit the record by hand
	backMax      = time.Hour
	strikeMemory = time.Hour
)

// Source is what the watcher observes; *node.Node implements it.
type Source interface {
	Config() *config.Config
	Snapshot() node.Status
}

// Run follows src until ctx ends. It follows configuration changes.
func Run(ctx context.Context, src Source, log *slog.Logger) {
	w := &watcher{src: src, log: log, dial: dialTCP}
	t := time.NewTicker(checkEvery)
	defer t.Stop()
	for {
		w.step(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func dialTCP(ctx context.Context, addr string) error {
	d := net.Dialer{Timeout: checkTimeout}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return c.Close()
}

type watcher struct {
	src     Source
	log     *slog.Logger
	dial    func(context.Context, string) error
	conf    []config.EntryFailover
	records []*record
}

func (w *watcher) step(ctx context.Context, now time.Time) {
	c := w.src.Config()
	if !reflect.DeepEqual(c.EntryFailover, w.conf) {
		w.conf, w.records = c.EntryFailover, nil
		for i := range w.conf {
			w.records = append(w.records, &record{conf: w.conf[i], health: make([]health, len(w.conf[i].Entries))})
		}
	}
	if len(w.records) == 0 {
		return
	}
	up := map[string]bool{}
	st := w.src.Snapshot()
	for i := range st.Peers {
		up[string(st.Peers[i].ID)] = st.Peers[i].State == node.PeerUp
	}
	var wg sync.WaitGroup
	for _, r := range w.records {
		wg.Go(func() {
			r.observe(w.probe(ctx, r.conf.Entries, up), now)
			if ctx.Err() == nil {
				r.settle(ctx, now, w.log.With("record", r.conf.Name))
			}
		})
	}
	wg.Wait()
}

// probe tells which entries work: the tunnel to them is up and, if a port is
// given, the public address answers on it.
func (w *watcher) probe(ctx context.Context, entries []config.FailoverEntry, up map[string]bool) []bool {
	ok := make([]bool, len(entries))
	var wg sync.WaitGroup
	for i, e := range entries {
		if !up[e.PeerID] {
			continue
		}
		if e.CheckPort == 0 {
			ok[i] = true
			continue
		}
		wg.Go(func() {
			ok[i] = w.dial(ctx, net.JoinHostPort(e.Address, strconv.Itoa(int(e.CheckPort)))) == nil
		})
	}
	wg.Wait()
	return ok
}

// health is the record of one entry.
type health struct {
	ok       bool
	since    time.Time // of the current state
	failedAt time.Time
	strikes  int
}

type record struct {
	conf    config.EntryFailover
	health  []health
	current string // the address the name has, "" when unknown
	readAt  time.Time
	retryAt time.Time
}

func (r *record) observe(ok []bool, now time.Time) {
	for i := range r.health {
		h := &r.health[i]
		if h.ok == ok[i] && !h.since.IsZero() {
			continue
		}
		if h.ok && !ok[i] {
			if now.Sub(h.failedAt) > strikeMemory {
				h.strikes = 0
			}
			h.failedAt = now
			h.strikes = min(h.strikes+1, 16)
		}
		h.ok, h.since = ok[i], now
	}
}

// proof is how long an entry must have worked before the name moves back to
// it. It doubles with each recent failure, so a flapping server does not
// drag the users along.
func (r *record) proof(h *health) time.Duration {
	back := r.conf.Back.D()
	return min(back<<max(0, h.strikes-1), max(back, backMax))
}

// choose returns the entry the name should have, or -1 to leave it alone.
func (r *record) choose(now time.Time) int {
	at := -1
	for i := range r.conf.Entries {
		if sameAddr(r.conf.Entries[i].Address, r.current) {
			at = i
		}
	}
	if at >= 0 && r.health[at].ok {
		for i := range at {
			if h := &r.health[i]; h.ok && now.Sub(h.since) >= r.proof(h) {
				return i
			}
		}
		return -1
	}
	// The current entry must have been down long enough to rule out a blip.
	// An address nobody configured is replaced under the same patience.
	for i := range r.health {
		if h := &r.health[i]; i != at && h.ok {
			if at >= 0 && now.Sub(r.health[at].since) < r.conf.After.D() {
				return -1
			}
			if at < 0 && now.Sub(h.since) < r.conf.After.D() {
				continue
			}
			return i
		}
	}
	return -1 // nothing works from here: perhaps this node is the one cut off
}

func (r *record) settle(ctx context.Context, now time.Time, log *slog.Logger) {
	if now.Before(r.retryAt) {
		return
	}
	p, err := newProvider(r.conf)
	if err == nil && (r.current == "" || now.Sub(r.readAt) >= recheckEvery) {
		var addr string
		if addr, err = p.read(ctx); err == nil {
			// A webhook cannot be read: assume the preferred entry.
			if addr == "" && r.current == "" {
				addr = r.conf.Entries[0].Address
			}
			if addr != "" {
				r.current = addr
			}
			r.readAt = now
		}
	}
	if err != nil {
		r.retryAt = now.Add(retryAfter)
		log.Warn("entry failover: cannot read the DNS record", "err", err)
		return
	}
	i := r.choose(now)
	if i < 0 {
		return
	}
	to := r.conf.Entries[i]
	if err := p.write(ctx, to, r.current); err != nil {
		r.retryAt = now.Add(retryAfter)
		log.Error("entry failover: cannot move the DNS record", "to", to.PeerID, "err", err)
		return
	}
	log.Warn("entry failover: DNS record moved", "from", r.current, "to", to.Address, "peer", to.PeerID)
	r.current, r.readAt = to.Address, now
}

func sameAddr(a, b string) bool {
	x, err1 := netip.ParseAddr(a)
	y, err2 := netip.ParseAddr(b)
	return err1 == nil && err2 == nil && x.Unmap() == y.Unmap()
}

// Move is what the webhook receives.
type Move struct {
	Kind string    `json:"kind"` // entry.failover
	Name string    `json:"name"`
	Peer string    `json:"peer"`
	From string    `json:"from,omitempty"`
	To   string    `json:"to"`
	At   time.Time `json:"at"`
}

func (m Move) body() []byte {
	raw, err := json.Marshal(m)
	if err != nil {
		panic(fmt.Sprint("entryfailover: ", err)) // plain fields always encode
	}
	return raw
}
