package node

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"marmot/internal/core"
)

const (
	quotaTick  = time.Second
	quotaRetry = time.Minute // after the database refused a reset
)

// quotaPeriodStart is when the period containing now began, local time.
func quotaPeriodStart(period string, now time.Time) (time.Time, bool) {
	y, m, d := now.Date()
	switch period {
	case "daily":
	case "weekly":
		d -= (int(now.Weekday()) + 1) % 7 // back to Saturday
	case "monthly":
		d = 1
	default:
		return time.Time{}, false
	}
	return time.Date(y, m, d, 0, 0, 0, 0, now.Location()), true
}

// quotaPeriods restarts the counters of tunnels whose period is over. Only
// guardLoop uses it. The start of the period last counted is kept beside the
// counters, so a period that ended while the node was down is noticed.
type quotaPeriods struct {
	next    time.Time
	started map[core.NodeID]uint64
}

func (p *quotaPeriods) check(n *Node, now time.Time) {
	if now.Before(p.next) {
		return
	}
	p.next = now.Add(quotaTick)
	type due struct {
		id       core.NodeID
		start    uint64
		counters []*core.QuotaCounter
	}
	var all []due
	n.mu.RLock()
	for id, tr := range n.tunnels {
		start, ok := quotaPeriodStart(tr.cfg.Policy.QuotaReset, now)
		if !ok {
			continue
		}
		d := due{id: id, start: uint64(max(start.Unix(), 1)), counters: []*core.QuotaCounter{tr.quota}}
		for _, q := range tr.memberQuotas {
			d.counters = append(d.counters, q)
		}
		for _, q := range tr.serviceQuotas {
			d.counters = append(d.counters, q)
		}
		all = append(all, d)
	}
	n.mu.RUnlock()
	for _, d := range all {
		if err := p.restart(n, d.id, d.start, uint64(now.Unix()), d.counters); err != nil {
			n.log.Error("quota period not restarted", "tunnel", d.id, "error", err)
			p.next = now.Add(quotaRetry)
		}
	}
}

func (p *quotaPeriods) restart(n *Node, id core.NodeID, start, now uint64, counters []*core.QuotaCounter) error {
	if p.started == nil {
		p.started = map[core.NodeID]uint64{}
	}
	key := n.creditKey("period", string(id))
	last, known := p.started[id]
	if !known {
		last = n.credit.loaded[key]
		p.started[id] = last
	}
	// A start in the future was written while the clock was wrong.
	if last >= start && last <= now {
		return nil
	}
	if last < start {
		for _, q := range counters {
			if err := q.Reset(); err != nil {
				return err
			}
		}
		n.log.Info("quota period started", "tunnel", id)
	}
	// Last, so that a crash in between repeats the reset, not skips it.
	if n.credit.store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := n.credit.store.AdvanceQuotaCredit(ctx, key, last, start); err != nil {
			return err
		}
	}
	p.started[id] = start
	return nil
}

// creditKey names one durable counter of this node.
func (n *Node) creditKey(scope ...string) string {
	key, _ := json.Marshal(append([]string{fmt.Sprintf("%x", n.identity.PublicKey())}, scope...))
	return string(key)
}
