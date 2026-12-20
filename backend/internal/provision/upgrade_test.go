package provision

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type upgradeLab struct {
	*lab
	op Operation
}

func (l *upgradeLab) Inspect(_ context.Context, h Host, _ Operation) error {
	if l.fail == "legacy" {
		return errLegacy
	}
	return l.step("inspect " + h.ID)
}
func (l *upgradeLab) Replace(_ context.Context, h Host, _ Operation, _ []byte) error {
	if l.fail == "drain" {
		return errDrain
	}
	return l.step("replace " + h.ID)
}
func (l *upgradeLab) Restore(_ context.Context, h Host, _ Operation) error {
	return l.step("restore " + h.ID)
}
func (l *upgradeLab) Begin(_ context.Context, op Operation) error { l.op = op; return l.step("begin") }
func (l *upgradeLab) Healthy(_ context.Context, h Host, _ Deployment) error {
	return l.step("health " + h.ID)
}
func (l *upgradeLab) Complete(context.Context, Operation) error { return l.step("commit") }

func TestRollingUpgradeAndReplay(t *testing.T) {
	v := Inventory{Binary: filepath.Join(t.TempDir(), "candidate"), Digest: fmt.Sprintf("%x", sha256.Sum256([]byte("next")))}
	if err := os.WriteFile(v.Binary, []byte("next"), 0600); err != nil {
		t.Fatal(err)
	}
	d := Deployment{Plan: example(), Digest: strings.Repeat("a", 64), Attempt: strings.Repeat("X", 26)}
	for fail, want := range map[string]string{"": "ready", "legacy": "legacy", "drain": "drain", "inspect de": "preflight", "begin": "preflight", "replace de": "upgrade", "health ir": "verify", "commit": "verify"} {
		l := &upgradeLab{lab: &lab{t: t, fail: fail}}
		got := v.Upgrade(t.Context(), d, l, l)
		if got.Stage != want {
			t.Fatal(fail, got, l.calls)
		}
		if want == "preflight" && slices.Contains(l.calls, "replace nl") {
			t.Fatal(l.calls)
		}
		if fail == "" && !slices.Equal(l.calls[4:], []string{"begin", "replace nl", "health nl", "replace de", "health de", "replace ir", "health ir", "replace ir2", "health ir2", "commit"}) {
			t.Fatal(l.calls)
		}
		if fail == "health ir" {
			if !slices.Equal(l.calls[len(l.calls)-3:], []string{"restore ir", "restore de", "restore nl"}) {
				t.Fatal(l.calls)
			}
			l.calls = nil
			missing, err := l.op.Recover(t.Context(), "controller", l)
			if err != nil || len(missing) != 0 || !slices.Equal(l.calls, []string{"restore ir2", "restore ir", "restore de", "restore nl"}) {
				t.Fatal(l.calls, err)
			}
			l.op.Token = "invalid"
			if _, err = l.op.Recover(t.Context(), "controller", l); err == nil {
				t.Fatal("corrupt journal accepted")
			}
		}
	}
}
