package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func auditTargets(t *testing.T, s *Store) string {
	t.Helper()
	rows, _, err := s.ListAudit(t.Context(), 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	out := ""
	for _, row := range rows {
		out += row.Target
	}
	return out
}

func TestPruneAudit(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	const age = 180 * 24 * time.Hour
	keep := AuditRetention{Rows: 3, FailedLogins: 3, Age: age, Batch: 2}
	if err := s.PruneAudit(ctx, keep); err != nil {
		t.Fatal("empty log:", err)
	}
	add := func(target string, at time.Time) {
		if err := s.AddAudit(ctx, AuditEntry{At: at, Admin: "a", Action: "x", Target: target}); err != nil {
			t.Fatal(err)
		}
	}
	add("a", now.Add(-age-time.Millisecond)) // too old
	add("b", now.Add(-age))                  // exactly at the limit: kept
	add("c", now.Add(-time.Hour))
	if err := s.PruneAudit(ctx, keep); err != nil {
		t.Fatal(err)
	}
	if got := auditTargets(t, s); got != "cb" {
		t.Fatalf("after age pruning: %q", got)
	}
	add("d", now)
	add("e", now)
	if err := s.PruneAudit(ctx, keep); err != nil {
		t.Fatal(err)
	}
	if got := auditTargets(t, s); got != "edc" {
		t.Fatalf("after row pruning: %q", got)
	}
	// Exactly at the row limit nothing more goes.
	if err := s.PruneAudit(ctx, keep); err != nil {
		t.Fatal(err)
	}
	now = now.Add(age)
	if err := s.PruneAudit(ctx, keep); err != nil {
		t.Fatal(err)
	}
	if got := auditTargets(t, s); got != "ed" {
		t.Fatalf("after the clock moved: %q", got)
	}
	// Ids are never reused, so cursors stay valid.
	add("f", now)
	rows, _, err := s.ListAudit(ctx, 0, 1)
	if err != nil || rows[0].ID != 6 {
		t.Fatal(rows, err)
	}
}

func addRows(t *testing.T, s *Store, action, targets string) {
	t.Helper()
	for _, target := range targets {
		if err := s.AddAudit(t.Context(), AuditEntry{Admin: "a", Action: action, Target: string(target)}); err != nil {
			t.Fatal(err)
		}
	}
}

// Anyone who can reach the login page writes failed logins; they must not
// push out the record of what administrators did.
func TestPruneAuditCapsFailedLoginsApart(t *testing.T) {
	s := openTest(t)
	keep := AuditRetention{Rows: 3, FailedLogins: 2, Age: time.Hour, Batch: 2}
	addRows(t, s, "peer.delete", "abc")
	addRows(t, s, "login.fail", "123456789")
	if err := s.PruneAudit(t.Context(), keep); err != nil {
		t.Fatal(err)
	}
	if got := auditTargets(t, s); got != "98cba" {
		t.Fatalf("kept %q", got)
	}
	addRows(t, s, "config.update", "de")
	if err := s.PruneAudit(t.Context(), keep); err != nil {
		t.Fatal(err)
	}
	if got := auditTargets(t, s); got != "ed98c" {
		t.Fatalf("kept %q", got)
	}
}

// One statement over millions of rows would hold the only connection for
// seconds, so each batch is its own transaction.
func TestPruneAuditDeletesInBatches(t *testing.T) {
	s := openTest(t)
	keep := AuditRetention{Rows: 1, FailedLogins: 1, Age: time.Hour, Batch: 2}
	addRows(t, s, "x", "abcdefg")
	if _, err := s.db.ExecContext(t.Context(), `CREATE TRIGGER stop BEFORE DELETE ON audit WHEN old.target = 'e' BEGIN SELECT RAISE(ABORT, 'stop'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.PruneAudit(t.Context(), keep); err == nil {
		t.Fatal("the failed batch was not reported")
	}
	// The batches before the failing one stay done.
	if got := auditTargets(t, s); got != "gfe" {
		t.Fatalf("kept %q", got)
	}
}

// cancelledAfter reports cancellation once Err has been asked left times.
type cancelledAfter struct {
	context.Context
	left int
}

func (c *cancelledAfter) Err() error {
	if c.left == 0 {
		return context.Canceled
	}
	c.left--
	return nil
}

// Cancelling at any moment leaves whole batches done and nothing else.
func TestPruneAuditStopsBetweenBatches(t *testing.T) {
	stopped := map[string]bool{}
	for calls := range 12 {
		s := openTest(t)
		addRows(t, s, "x", "abcdefg")
		ctx := &cancelledAfter{Context: context.Background(), left: calls}
		err := s.PruneAudit(ctx, AuditRetention{Rows: 1, FailedLogins: 1, Age: time.Hour, Batch: 2})
		got := auditTargets(t, s)
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if err == nil {
			continue
		}
		stopped[got] = true
	}
	for got := range stopped {
		if got != "gfedcba" && got != "gfedc" && got != "gfe" && got != "g" {
			t.Errorf("stopped inside a batch: %q", got)
		}
	}
	if !stopped["gfedc"] {
		t.Error("never stopped between two batches:", stopped)
	}
}
