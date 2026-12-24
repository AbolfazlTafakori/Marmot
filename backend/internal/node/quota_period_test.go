package node

import (
	"context"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/store"
)

func TestQuotaPeriodStart(t *testing.T) {
	now := time.Date(2026, 3, 3, 15, 4, 5, 0, time.UTC) // a Tuesday
	for period, want := range map[string]time.Time{
		"daily":   time.Date(2026, 3, 3, 0, 0, 0, 0, time.UTC),
		"weekly":  time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC),
		"monthly": time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
	} {
		if got, ok := quotaPeriodStart(period, now); !ok || !got.Equal(want) {
			t.Errorf("%s: %v, want %v", period, got, want)
		}
	}
	saturday := time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC)
	if got, _ := quotaPeriodStart("weekly", saturday); !got.Equal(saturday) {
		t.Errorf("Saturday belongs to the week before: %v", got)
	}
	if _, ok := quotaPeriodStart("", now); ok {
		t.Error("a lifetime quota has a period")
	}
}

func TestQuotaPeriodRestartsUsage(t *testing.T) {
	id, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	open := func() (*Node, *tunnelRuntime, *store.Store) {
		db, err := store.Open(context.Background(), dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		n, err := New(&config.Config{}, id, Options{QuotaStore: db})
		if err != nil {
			t.Fatal(err)
		}
		if err := n.loadCredit(); err != nil {
			t.Fatal(err)
		}
		tr := newTunnelRuntime(config.Tunnel{ID: "t",
			Services: []config.TunnelService{{ID: "web", Kind: "port", Quota: 1000}},
			Policy:   config.TunnelPolicy{Quota: 1000, QuotaReset: "daily"},
			Members:  []config.TunnelMember{{PeerID: "p", Quota: 1000}}}, nil)
		n.bindTunnel(tr)
		n.tunnels = map[core.NodeID]*tunnelRuntime{"t": tr}
		return n, tr, db
	}
	use := func(tr *tunnelRuntime) {
		t.Helper()
		all := []*core.QuotaCounter{tr.quota, tr.memberQuotas["p"], tr.serviceQuotas["web"]}
		if !core.ChargeHierarchy(all, 1000) || !tr.quota.Exceeded() {
			t.Fatal("the quota did not fill")
		}
	}
	used := func(tr *tunnelRuntime) uint64 {
		return tr.quota.Used() + tr.memberQuotas["p"].Used() + tr.serviceQuotas["web"].Used()
	}
	day := time.Date(2026, 3, 3, 12, 0, 0, 0, time.Local)
	n, tr, db := open()
	var p quotaPeriods
	p.check(n, day)
	use(tr)
	p.check(n, day.Add(11*time.Hour))
	if used(tr) != 3000 {
		t.Fatalf("usage changed within the day: %d", used(tr))
	}
	p.check(n, day.Add(13*time.Hour))
	if used(tr) != 0 || tr.quota.Exceeded() {
		t.Fatalf("a new day kept %d bytes", used(tr))
	}
	use(tr)
	_ = db.Close()

	// A restart on the same day keeps the usage, one on the next does not.
	n, tr, db = open()
	p = quotaPeriods{}
	p.check(n, day.Add(14*time.Hour))
	if used(tr) != 3000 {
		t.Fatalf("a restart left %d bytes", used(tr))
	}
	_ = db.Close()
	n, tr, _ = open()
	p = quotaPeriods{}
	p.check(n, day.Add(40*time.Hour))
	if used(tr) != 0 {
		t.Fatalf("the day that began while the node was down kept %d bytes", used(tr))
	}
	// A clock that was a year ahead must not stop the next resets.
	p.check(n, day.AddDate(1, 0, 0))
	use(tr)
	p.next = time.Time{}
	p.check(n, day.Add(41*time.Hour))
	if used(tr) != 3000 {
		t.Fatal("correcting the clock reset the usage")
	}
	p.check(n, day.Add(64*time.Hour))
	if used(tr) != 0 {
		t.Fatal("no reset after the clock was corrected")
	}
}
