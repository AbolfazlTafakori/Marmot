package store

import (
	"context"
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
	if err := s.PruneAudit(ctx, 3, age); err != nil {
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
	if err := s.PruneAudit(ctx, 3, age); err != nil {
		t.Fatal(err)
	}
	if got := auditTargets(t, s); got != "cb" {
		t.Fatalf("after age pruning: %q", got)
	}
	add("d", now)
	add("e", now)
	if err := s.PruneAudit(ctx, 3, age); err != nil {
		t.Fatal(err)
	}
	if got := auditTargets(t, s); got != "edc" {
		t.Fatalf("after row pruning: %q", got)
	}
	// Exactly at the row limit nothing more goes.
	if err := s.PruneAudit(ctx, 3, age); err != nil {
		t.Fatal(err)
	}
	now = now.Add(age)
	if err := s.PruneAudit(ctx, 3, age); err != nil {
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
