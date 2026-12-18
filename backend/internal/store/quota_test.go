package store

import (
	"context"
	"math"
	"os"
	"os/exec"
	"testing"
)

func TestQuotaCreditRejectsStaleCheckpoint(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.AdvanceQuotaCredit(ctx, "scope", 0, math.MaxUint64); err != nil {
		t.Fatal(err)
	}
	if s.AdvanceQuotaCredit(ctx, "scope", 0, 9) == nil || s.AdvanceQuotaCredit(ctx, "scope", 10, 8) == nil {
		t.Fatal("accepted stale writer")
	}
	totals, err := s.QuotaCredit(ctx)
	if err != nil || totals["scope"] != math.MaxUint64 {
		t.Fatal(totals, err)
	}
	if _, err = s.db.ExecContext(ctx, "UPDATE quota_credit SET upper_bytes='not-a-number'"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.QuotaCredit(ctx); err == nil {
		t.Fatal("invalid credit silently reset")
	}
}

func TestQuotaCreditAfterProcessExit(t *testing.T) {
	ctx := context.Background()
	if os.Getenv("MARMOT_TEST_CREDIT_CHILD") == "1" {
		db, err := Open(ctx, ".")
		if err != nil {
			t.Fatal(err)
		}
		if err := db.AdvanceQuotaCredit(ctx, "scope", 0, 1234); err != nil {
			t.Fatal(err)
		}
		os.Exit(29)
	}
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestQuotaCreditAfterProcessExit$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "MARMOT_TEST_CREDIT_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 29 {
		t.Fatalf("child: %v %s", err, out)
	}
	db, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	restored, err := db.QuotaCredit(ctx)
	if err != nil || restored["scope"] != 1234 {
		t.Fatal(restored, err)
	}
}
