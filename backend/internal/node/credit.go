package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"marmot/internal/core"
)

// QuotaStore is optional for embedded users. The daemon supplies its existing
// panel database. No customer payload or endpoint credentials are stored.
type QuotaStore interface {
	QuotaCredit(context.Context) (map[string]uint64, error)
	AdvanceQuotaCredit(context.Context, string, uint64, uint64) error
}

// Only lifecycle operations change the registry. A detached stream retains
// its original counter if its scope is removed and later added again.
type quotaRegistry struct {
	store  QuotaStore
	loaded map[string]uint64
	live   map[string]*core.QuotaCounter
}

func (n *Node) loadCredit() error {
	if n.credit.store == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	values, err := n.credit.store.QuotaCredit(ctx)
	if err != nil {
		return fmt.Errorf("restore quotas: %w", err)
	}
	n.credit.loaded = values
	n.credit.live = make(map[string]*core.QuotaCounter)
	return nil
}

func (n *Node) bindCredit(q *core.QuotaCounter, scope ...string) *core.QuotaCounter {
	r := &n.credit
	if r.store == nil || q == nil {
		return q
	}
	keyBytes, _ := json.Marshal(append([]string{fmt.Sprintf("%x", n.identity.PublicKey())}, scope...))
	key := string(keyBytes)
	if prev := r.live[key]; prev != nil {
		prev.SetLimit(q.Limit())
		return prev
	}
	persist := func(prev, next uint64) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := r.store.AdvanceQuotaCredit(ctx, key, prev, next)
		if err != nil {
			n.log.Error("quota reservation failed", "scope", scope, "error", err)
		}
		return err
	}
	counter := core.NewJournaledQuota(q.Limit(), r.loaded[key], persist)
	r.live[key] = counter
	return counter
}

func (n *Node) bindPeers() {
	if n.credit.store == nil {
		return
	}
	for id, p := range n.policies {
		p.quota = n.bindCredit(p.quota, "peer", string(id))
	}
}

func (n *Node) bindTunnel(tr *tunnelRuntime) {
	if n.credit.store == nil {
		return
	}
	tr.serviceQuotas = make(map[string]*core.QuotaCounter)
	for i := range tr.cfg.Services {
		sv := &tr.cfg.Services[i]
		if sv.Kind == "port" {
			tr.serviceQuotas[sv.ID] = n.bindCredit(core.NewQuotaCounter(uint64(sv.Quota)), "service", string(tr.id), sv.ID)
		}
	}
	tr.quota = n.bindCredit(tr.quota, "tunnel", string(tr.id))
	for id, q := range tr.memberQuotas {
		tr.memberQuotas[id] = n.bindCredit(q, "member", string(tr.id), string(id))
	}
}

func (n *Node) settleCredit() error {
	var errs []error
	for _, q := range n.credit.live {
		if err := q.SettleQuota(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
