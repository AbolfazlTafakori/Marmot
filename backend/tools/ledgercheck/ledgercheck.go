// Package ledgercheck validates the Marmot remediation ledger (JSON source of
// truth) and renders the human-readable Markdown report from the same data,
// enforcing all Section 2 anti-tamper and freshness invariants.
package ledgercheck

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Valid statuses for ledger rows.
const (
	StatusPending  = "PENDING"
	StatusRunning  = "RUNNING"
	StatusFail     = "FAIL"
	StatusBlocked  = "BLOCKED"
	StatusVerified = "VERIFIED"
	StatusNA       = "N/A"
)

// EvidenceFile binds one raw output file to its verified SHA-256 and exit code.
type EvidenceFile struct {
	Path     string `json:"path"`
	SHA256   string `json:"sha256"`
	ExitCode int    `json:"exit_code"`
	TestsRun int    `json:"tests_run"`
	Passed   int    `json:"passed"`
	Failed   int    `json:"failed"`
	Skipped  int    `json:"skipped"`
	Duration string `json:"duration"`
	Command  string `json:"command"`
}

// Row is one traceable requirement or sub-requirement in the remediation ledger.
type Row struct {
	ID                string         `json:"id"`
	ParentID          string         `json:"parent_id,omitempty"`
	Children          []string       `json:"children,omitempty"`
	Source            string         `json:"source"`
	OldPhase          string         `json:"old_phase"`
	Stage             string         `json:"stage"`
	Contract          string         `json:"contract"`
	RealPath          string         `json:"real_path"`
	TestName          string         `json:"test_name"`
	NegativeControl   string         `json:"negative_control"`
	Status            string         `json:"status"`
	NAReason          string         `json:"na_reason,omitempty"`
	RiskOrBlocker     string         `json:"risk_or_blocker,omitempty"`
	NextStep          string         `json:"next_step,omitempty"`
	InputManifestHash string         `json:"input_manifest_hash,omitempty"`
	Evidence          []EvidenceFile `json:"evidence,omitempty"`
}

// StageSummary records the stage-level gate decision (R00..R15).
type StageSummary struct {
	Stage             string `json:"stage"`
	Title             string `json:"title"`
	Status            string `json:"status"` // PENDING | RUNNING | PASS | FAIL | BLOCKED
	InputManifestHash string `json:"input_manifest_hash,omitempty"`
	Notes             string `json:"notes"`
}

// Environment records the exact execution environment metadata.
type Environment struct {
	Commit    string `json:"commit"`
	OS        string `json:"os"`
	GoVersion string `json:"go_version"`
	NodeVer   string `json:"node_version"`
	LintVer   string `json:"lint_version"`
	StartedAt string `json:"started_at"`
	UpdatedAt string `json:"updated_at"`
}

// Ledger is the single machine-readable source of truth for the remediation round.
type Ledger struct {
	SchemaVersion      int            `json:"schema_version"`
	EffectiveInputHash string         `json:"effective_input_hash"`
	Environment        Environment    `json:"environment"`
	RequiredREQs       []string       `json:"required_reqs"`
	OldLedgerDiscrep   []string       `json:"old_ledger_discrepancies"`
	Stages             []StageSummary `json:"stages"`
	Rows               []Row          `json:"rows"`
}

// Load reads and parses a Ledger JSON file.
func Load(path string) (*Ledger, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var l Ledger
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, fmt.Errorf("parse ledger: %w", err)
	}
	return &l, nil
}

// HashFile computes the lowercase hex SHA-256 of path and its byte size.
func HashFile(path string) (string, int64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", 0, err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), int64(len(b)), nil
}

// ComputeInputManifestHash hashes all effective repo inputs (backend/ and
// frontend/ sources, configs, lockfiles) while excluding generated ledger
// files, docs/remediation-evidence, and build caches to prevent circularity.
func ComputeInputManifestHash(repoRoot string) (string, error) {
	var files []string
	roots := []string{"backend", "frontend"}
	for _, r := range roots {
		base := filepath.Join(repoRoot, r)
		err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				name := d.Name()
				if name == "node_modules" || name == "dist" || name == ".git" || name == "coverage" {
					return filepath.SkipDir
				}
				return nil
			}
			rel, _ := filepath.Rel(repoRoot, p)
			files = append(files, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	slices.Sort(files)
	h := sha256.New()
	for _, rel := range files {
		b, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
		if err != nil {
			return "", err
		}
		fsum := sha256.Sum256(b)
		_, _ = fmt.Fprintf(h, "%s:%x\n", rel, fsum)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Validate checks every Section 2 invariant against repoRoot and returns all
// violations found. currentManifestHash, when non-empty, is checked against
// every VERIFIED row to detect stale evidence after effective code changes.
func Validate(l *Ledger, repoRoot, currentManifestHash string) []error {
	var errs []error
	addErr := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}

	seenIDs := make(map[string]bool, len(l.Rows))
	byID := make(map[string]*Row, len(l.Rows))
	byStage := make(map[string][]*Row)

	for i := range l.Rows {
		r := &l.Rows[i]
		if r.ID == "" {
			addErr("row %d has empty id", i)
			continue
		}
		if seenIDs[r.ID] {
			addErr("duplicate row id: %s", r.ID)
			continue
		}
		seenIDs[r.ID] = true
		byID[r.ID] = r
		byStage[r.Stage] = append(byStage[r.Stage], r)

		switch r.Status {
		case StatusPending, StatusRunning, StatusFail, StatusBlocked, StatusVerified:
		case StatusNA:
			if strings.TrimSpace(r.NAReason) == "" {
				addErr("row %s has status N/A without explicit na_reason", r.ID)
			}
		default:
			addErr("row %s has invalid status %q", r.ID, r.Status)
		}

		if r.Status == StatusVerified {
			if len(r.Evidence) == 0 && len(r.Children) == 0 {
				addErr("row %s is VERIFIED with no evidence and no children", r.ID)
			}
			if currentManifestHash != "" && r.InputManifestHash != currentManifestHash {
				addErr("row %s has stale input_manifest_hash %q (current %q)", r.ID, r.InputManifestHash, currentManifestHash)
			}
			for _, ev := range r.Evidence {
				if ev.Path == "" {
					addErr("row %s has evidence with empty path", r.ID)
					continue
				}
				full := filepath.Join(repoRoot, filepath.FromSlash(ev.Path))
				gotHash, size, err := HashFile(full)
				if err != nil {
					addErr("row %s evidence missing %s: %v", r.ID, ev.Path, err)
					continue
				}
				if size == 0 {
					addErr("row %s evidence file is empty: %s", r.ID, ev.Path)
				}
				if !strings.EqualFold(gotHash, ev.SHA256) {
					addErr("row %s evidence sha256 mismatch for %s: ledger=%s actual=%s", r.ID, ev.Path, ev.SHA256, gotHash)
				}
				if ev.ExitCode != 0 {
					addErr("row %s is VERIFIED but evidence %s has non-zero exit_code=%d", r.ID, ev.Path, ev.ExitCode)
				}
				if ev.Failed > 0 {
					addErr("row %s is VERIFIED but evidence %s has failed=%d", r.ID, ev.Path, ev.Failed)
				}
				if ev.TestsRun <= 0 {
					addErr("row %s is VERIFIED but evidence %s reports tests_run=%d", r.ID, ev.Path, ev.TestsRun)
				}
			}
		}
	}

	// Ensure no required REQ was dropped.
	for _, req := range l.RequiredREQs {
		if !seenIDs[req] {
			addErr("required REQ missing from ledger: %s", req)
		}
	}

	// Ensure no parent row is VERIFIED while any child is open.
	for i := range l.Rows {
		r := &l.Rows[i]
		for _, cid := range r.Children {
			child, ok := byID[cid]
			if !ok {
				addErr("row %s references missing child %s", r.ID, cid)
				continue
			}
			if r.Status == StatusVerified && child.Status != StatusVerified && child.Status != StatusNA {
				addErr("parent row %s is VERIFIED while child %s is %s", r.ID, cid, child.Status)
			}
		}
	}

	// Ensure no stage is PASS while any row in that stage is not VERIFIED/N/A.
	for _, st := range l.Stages {
		if st.Status != "PASS" {
			continue
		}
		rows := byStage[st.Stage]
		if len(rows) == 0 {
			addErr("stage %s is PASS with zero tracked rows", st.Stage)
			continue
		}
		for _, r := range rows {
			if r.Status != StatusVerified && r.Status != StatusNA {
				addErr("stage %s is PASS while row %s is %s", st.Stage, r.ID, r.Status)
			}
		}
	}

	return errs
}

// RenderMarkdown generates the human-readable Markdown report directly from the
// validated Ledger struct so report and machine data never diverge.
func RenderMarkdown(l *Ledger) string {
	var sb strings.Builder
	sb.WriteString("# دفتر پیگیری و شواهد دور دوم اصلاحی Marmot (`docs/marmot-remediation-status.md`)\n\n")
	sb.WriteString("> منبع واحد ماشین\u200cخوان: [`docs/marmot-remediation-ledger.json`](marmot-remediation-ledger.json) · تولید خودکار توسط `backend/tools/ledgercheck`\n")
	fmt.Fprintf(&sb, "> شناسه کمیت: `%s` · هش ورودی مؤثر: `%s` · محیط: `%s` / `%s` / Node `%s` / lint `%s`\n\n",
		l.Environment.Commit, l.EffectiveInputHash, l.Environment.OS, l.Environment.GoVersion, l.Environment.NodeVer, l.Environment.LintVer)

	sb.WriteString("## ۱. گزارش اختلاف\u200cهای دفتر قدیمی (`docs/marmot-phase-status.md`)\n\n")
	for _, d := range l.OldLedgerDiscrep {
		fmt.Fprintf(&sb, "- %s\n", d)
	}
	sb.WriteString("\n## ۲. وضعیت مراحل دور دوم (`R00` تا `R15`)\n\n")
	sb.WriteString("| مرحله | عنوان | وضعیت | هش ورودی | یادداشت |\n|---|---|---|---|---|\n")
	for _, st := range l.Stages {
		h := st.InputManifestHash
		if len(h) > 12 {
			h = h[:12]
		}
		if h == "" {
			h = "—"
		}
		fmt.Fprintf(&sb, "| `%s` | %s | `%s` | `%s` | %s |\n", st.Stage, st.Title, st.Status, h, st.Notes)
	}

	sb.WriteString("\n## ۳. جدول کامل الزامات و ردیف\u200cهای قابل ردیابی\n\n")
	sb.WriteString("| شناسه | مرحله | وضعیت | منشأ / فاز قدیم | قرارداد و مسیر واقعی | آزمون و شاهد | ریسک / گام بعدی |\n|---|---|---|---|---|---|---|\n")
	for i := range l.Rows {
		r := &l.Rows[i]
		evStr := "—"
		if len(r.Evidence) > 0 {
			parts := make([]string, 0, len(r.Evidence))
			for _, e := range r.Evidence {
				shortH := e.SHA256
				if len(shortH) > 10 {
					shortH = shortH[:10]
				}
				parts = append(parts, fmt.Sprintf("%#q (exit=%d, tests=%d, sha256=%s)", e.Path, e.ExitCode, e.TestsRun, shortH))
			}
			evStr = strings.Join(parts, "; ")
		}
		fmt.Fprintf(&sb, "| `%s` | `%s` | `%s` | %s (%s) | %s · `%s` | %s · %s | %s |\n",
			r.ID, r.Stage, r.Status, r.Source, r.OldPhase, r.Contract, r.RealPath, r.TestName, evStr, r.RiskOrBlocker)
	}
	return sb.String()
}

// JoinErrors joins validation errors into a single error (or nil if empty).
func JoinErrors(errs []error) error {
	if len(errs) == 0 {
		return nil
	}
	return errors.Join(errs...)
}
