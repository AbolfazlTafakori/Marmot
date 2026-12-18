package ledgercheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLedgerCheckValidAndBrokenFixtures(t *testing.T) {
	dir := t.TempDir()
	evRel := "docs/remediation-evidence/r00/sample.log"
	evFull := filepath.Join(dir, filepath.FromSlash(evRel))
	if err := os.MkdirAll(filepath.Dir(evFull), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(evFull, []byte("ok marmot/internal/node 1.2s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	evHash, _, err := HashFile(evFull)
	if err != nil {
		t.Fatal(err)
	}
	emptyRel := "docs/remediation-evidence/r00/empty.log"
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(emptyRel)), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	emptyHash, _, _ := HashFile(filepath.Join(dir, filepath.FromSlash(emptyRel)))

	const manifest = "abc123def456"

	makeValid := func() *Ledger {
		return &Ledger{
			SchemaVersion:      1,
			EffectiveInputHash: manifest,
			RequiredREQs:       []string{"REQ-01-01"},
			Stages: []StageSummary{
				{Stage: "R00", Title: "Baseline", Status: "PASS", InputManifestHash: manifest},
			},
			Rows: []Row{
				{
					ID:                "REQ-01-01",
					Stage:             "R00",
					Status:            StatusVerified,
					Children:          []string{"REQ-01-01.a"},
					InputManifestHash: manifest,
				},
				{
					ID:                "REQ-01-01.a",
					ParentID:          "REQ-01-01",
					Stage:             "R00",
					Status:            StatusVerified,
					InputManifestHash: manifest,
					Evidence: []EvidenceFile{{
						Path:     evRel,
						SHA256:   evHash,
						ExitCode: 0,
						TestsRun: 5,
						Passed:   5,
					}},
				},
			},
		}
	}

	// Valid ledger must pass with 0 errors.
	if errs := Validate(makeValid(), dir, manifest); len(errs) != 0 {
		t.Fatalf("valid ledger failed validation: %v", errs)
	}

	// Negative control 1: duplicate row ID.
	l := makeValid()
	l.Rows = append(l.Rows, l.Rows[1])
	assertHasErr(t, Validate(l, dir, manifest), "duplicate row id")

	// Negative control 2: missing required REQ.
	l = makeValid()
	l.RequiredREQs = append(l.RequiredREQs, "REQ-99-99")
	assertHasErr(t, Validate(l, dir, manifest), "required REQ missing")

	// Negative control 3: missing evidence file path.
	l = makeValid()
	l.Rows[1].Evidence[0].Path = "docs/remediation-evidence/r00/does-not-exist.log"
	assertHasErr(t, Validate(l, dir, manifest), "evidence missing")

	// Negative control 4: empty evidence file.
	l = makeValid()
	l.Rows[1].Evidence[0].Path = emptyRel
	l.Rows[1].Evidence[0].SHA256 = emptyHash
	assertHasErr(t, Validate(l, dir, manifest), "evidence file is empty")

	// Negative control 5: wrong SHA-256 hash.
	l = makeValid()
	l.Rows[1].Evidence[0].SHA256 = "0000000000000000000000000000000000000000000000000000000000000000"
	assertHasErr(t, Validate(l, dir, manifest), "sha256 mismatch")

	// Negative control 6: green stage / parent with open child.
	l = makeValid()
	l.Rows[1].Status = StatusPending
	errs := Validate(l, dir, manifest)
	assertHasErr(t, errs, "parent row REQ-01-01 is VERIFIED while child")
	assertHasErr(t, errs, "stage R00 is PASS while row")

	// Negative control 7: zero tests executed on VERIFIED row.
	l = makeValid()
	l.Rows[1].Evidence[0].TestsRun = 0
	assertHasErr(t, Validate(l, dir, manifest), "tests_run=0")

	// Negative control 8: stale result after effective input change.
	l = makeValid()
	assertHasErr(t, Validate(l, dir, "different-manifest-hash"), "stale input_manifest_hash")

	// Negative control 9: VERIFIED contradicts non-zero exit code.
	l = makeValid()
	l.Rows[1].Evidence[0].ExitCode = 1
	assertHasErr(t, Validate(l, dir, manifest), "non-zero exit_code=1")
}

func assertHasErr(t *testing.T, errs []error, substr string) {
	t.Helper()
	for _, err := range errs {
		if strings.Contains(err.Error(), substr) {
			return
		}
	}
	t.Fatalf("expected error containing %q, got %v", substr, errs)
}
