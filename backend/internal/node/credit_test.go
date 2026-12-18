package node

import (
	"context"
	"testing"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/store"
)

func TestDurableQuotaRestart(t *testing.T) {
	id, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	open := func() (*Node, *store.Store) {
		db, err := store.Open(context.Background(), dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		n, err := New(&config.Config{}, id, Options{QuotaStore: db})
		if err != nil {
			t.Fatal(err)
		}
		if err = n.loadCredit(); err != nil {
			t.Fatal(err)
		}
		return n, db
	}
	bind := func(n *Node, tid string) *tunnelRuntime {
		tr := newTunnelRuntime(config.Tunnel{ID: tid, Services: []config.TunnelService{{ID: "web", Kind: "port", Quota: 100}}, Policy: config.TunnelPolicy{Quota: 100000}, Members: []config.TunnelMember{{PeerID: "same", Quota: 3000}}}, nil)
		n.bindTunnel(tr)
		return tr
	}
	a, db := open()
	one, two := bind(a, "one"), bind(a, "two")
	svc, ok := one.serviceQuotas["web"].Reserve(18)
	if !ok {
		t.Fatal("service admission")
	}
	svc.Commit(17)
	if two.serviceQuotas["web"].Used() != 0 {
		t.Fatal("service quota leaked")
	}
	q := one.memberQuotas["same"]
	lease, ok := q.Reserve(100)
	if !ok {
		t.Fatal("reserve")
	}
	lease.Commit(73)
	if one.quota.Used() != 0 || two.memberQuotas["same"].Used() != 0 {
		t.Fatal("scope leak")
	}
	if bind(a, "one").memberQuotas["same"] != q {
		t.Fatal("recreated counter")
	}
	if err := a.settleCredit(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	b, db := open()
	if bind(b, "one").serviceQuotas["web"].Used() != 17 {
		t.Fatal("service counter lost")
	}
	restored := bind(b, "one").memberQuotas["same"]
	if restored.Used() != 73 {
		t.Fatalf("clean restart %d", restored.Used())
	}
	lease, ok = restored.Reserve(10)
	if !ok {
		t.Fatal("reserve 10")
	}
	lease.Commit(10)
	// Reopen without settling, as after process loss.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	c, db := open()
	post := bind(c, "one").memberQuotas["same"]
	if post.Used() != 85 {
		t.Fatalf("expected 83 committed plus two bytes credit, got %d", post.Used())
	}
	if _, ok := post.Reserve(2916); ok {
		t.Fatal("crash bypassed cap")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := post.Reserve(1); ok || post.Used() != 85 {
		t.Fatal("admitted without storage")
	}
	if err := c.loadCredit(); err == nil {
		t.Fatal("lost database must not reset quota")
	}
}

func TestDurableQuotaConcurrent(t *testing.T) {
	var stored uint64
	q := core.NewJournaledQuota(10000, 0, func(prev, next uint64) error {
		if prev != stored {
			t.Errorf("stale credit %d vs %d", prev, stored)
		}
		stored = next
		return nil
	})
	done := make(chan int, 16)
	for range 16 {
		go func() {
			count := 0
			for {
				lease, ok := q.Reserve(1)
				if !ok {
					break
				}
				lease.Commit(1)
				count++
			}
			done <- count
		}()
	}
	total := 0
	for range 16 {
		total += <-done
	}
	if total != 10000 || stored != 10000 || q.Used() != 10000 {
		t.Fatal(total, stored, q.Used())
	}
}
