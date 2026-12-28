package api

import (
	"context"
	"testing"
	"time"

	"marmot/internal/store"
)

func addOldAudit(t *testing.T, f *fixture) {
	t.Helper()
	at := time.Now().Add(-store.AuditKeepAge - time.Hour)
	if err := f.store.AddAudit(t.Context(), store.AuditEntry{At: at, Admin: "old", Action: "old", Target: "old"}); err != nil {
		t.Fatal(err)
	}
}

func oldAudits(t *testing.T, f *fixture) int {
	t.Helper()
	n := 0
	for _, action := range auditActions(t, f) {
		if action == "old" {
			n++
		}
	}
	return n
}

func TestAuditIsPrunedAtStartAndHourly(t *testing.T) {
	f := newFixture(t)
	now := time.Now()
	f.srv.now = func() time.Time { return now }

	addOldAudit(t, f)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); f.srv.maintain(ctx) }()
	for end := time.Now().Add(5 * time.Second); oldAudits(t, f) != 0 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if oldAudits(t, f) != 0 {
		t.Fatal("not pruned at start")
	}

	addOldAudit(t, f)
	now = now.Add(59 * time.Minute)
	f.srv.pruneAudit(t.Context())
	if oldAudits(t, f) != 1 {
		t.Fatal("pruned twice within an hour")
	}
	now = now.Add(time.Minute)
	f.srv.pruneAudit(t.Context())
	if oldAudits(t, f) != 0 {
		t.Fatal("not pruned after an hour")
	}
}
