package provision

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

type changeLab struct {
	*lab
	op Operation
}

func (l *changeLab) Begin(_ context.Context, op Operation) error { l.op = op; return l.step("begin") }
func (l *changeLab) Healthy(_ context.Context, h Host, d Deployment) error {
	if d.Keys[h.ID] == "" || d.Keys["nl"] != "" || d.installID("extra") != l.op.Token {
		return errors.New("bad identity")
	}
	if l.fail == "health" {
		return errors.New("health")
	}
	return nil
}
func (l *changeLab) Complete(context.Context, Operation) error            { return l.step("complete") }
func (l *changeLab) Stage(context.Context, Host, Operation, []byte) error { return l.step("stage") }
func (l *changeLab) Detach(context.Context, Host, Operation) error        { return l.step("detach") }
func (l *changeLab) Bundle(context.Context, Host, string, []byte) error   { return l.step("bundle") }
func (l *changeLab) Activate(context.Context, Host, Operation) error      { return nil }
func (l *changeLab) Restore(_ context.Context, h Host, _ Operation) error {
	return l.step("restore " + h.ID)
}
func (l *changeLab) Due(context.Context, Host, Operation) (bool, error)     { return false, nil }
func (l *changeLab) Inspect(context.Context, Host, Operation) error         { return nil }
func (l *changeLab) Replace(context.Context, Host, Operation, []byte) error { return nil }
func TestMembershipRollback(t *testing.T) {
	v := Inventory{Binary: filepath.Join(t.TempDir(), "core"), Digest: fmt.Sprintf("%x", sha256.Sum256([]byte("binary")))}
	if err := os.WriteFile(v.Binary, []byte("binary"), 0600); err != nil {
		t.Fatal(err)
	}
	d := genDeployment(t)
	d.Digest = v.Digest
	next := d.Plan
	next.Exits = []Host{d.Plan.Exits[0], {ID: "extra", IP: "203.0.113.8", SSHPort: 22}}
	for _, fail := range []string{"", "begin", "stage", "detach", "health", "complete", "bundle", "start extra"} {
		l := &changeLab{lab: &lab{t: t, fail: fail, keys: map[string]string{"extra": genDeployment(t).Keys["ir"]}}}
		r := v.ChangeMembers(t.Context(), d, next, l, l)
		if (fail == "") != (r.Stage == "ready") || len(r.Unconfirmed) > 0 {
			t.Fatal(fail, r, l.calls)
		}
		if fail != "" && fail != "begin" && (!l.released || !slices.Contains(l.calls, "rollback extra")) {
			t.Fatal(fail, l.calls)
		}
		if fail == "complete" {
			l.calls = nil
			unconfirmed, e := l.op.Recover(t.Context(), "controller", l)
			if e != nil || len(unconfirmed) > 0 || !slices.Contains(l.calls, "restore nl") || !slices.Contains(l.calls, "rollback extra") {
				t.Fatal(e, l.calls)
			}
		}
	}
	next.Exits[1].IP = d.Plan.Exits[1].IP
	if d.Plan.CanReplace(next, "") {
		t.Fatal("renamed host reused pinned endpoint")
	}
}
