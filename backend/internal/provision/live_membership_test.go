package provision

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

type liveChange struct {
	*changeLab
	mu    sync.Mutex
	drain bool
}

func (l *liveChange) step(_ context.Context, h Host, _ Operation, action string, _ []byte) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return "v2:5", l.lab.step(action + " " + h.ID)
}
func (l *liveChange) Detach(_ context.Context, h Host, _ Operation) error {
	if l.drain {
		return errDrain
	}
	return l.lab.step("detach " + h.ID)
}
func TestLiveMembership(t *testing.T) {
	v := Inventory{Binary: filepath.Join(t.TempDir(), "marmot"), Digest: fmt.Sprintf("%x", sha256.Sum256([]byte("binary")))}
	if err := os.WriteFile(v.Binary, []byte("binary"), 0600); err != nil {
		t.Fatal(err)
	}
	d := genDeployment(t)
	d.Digest = v.Digest
	next := d.Plan
	next.Exits = []Host{d.Plan.Exits[0], {ID: "extra", IP: "203.0.113.8", SSHPort: 22}}
	for _, fail := range []string{"probe-members ir", "warm-gen ir", "start extra", "check-gen de", "switch-gen ir2", "pause-gen nl", "health", "complete", ""} {
		l := &liveChange{changeLab: &changeLab{lab: &lab{t: t, fail: fail, keys: map[string]string{"extra": genDeployment(t).Keys["ir"]}}}}
		r := v.ChangeMembersWithTraffic(t.Context(), d, next, l, l, "ir")
		if (fail == "") != (r.Stage == "ready") || len(r.Unconfirmed) > 0 || slices.Contains(l.calls, "detach nl") {
			t.Fatal(fail, r, l.calls)
		}
		if fail == "probe-members ir" {
			if slices.Contains(l.calls, "begin") {
				t.Fatal(l.calls)
			}
			continue
		}
		if !l.op.Live || l.op.Slot != 1 || !l.op.Valid("") {
			t.Fatal(fail, r, l.calls)
		}
		if fail != "" {
			if !slices.Contains(l.calls, "rollback extra") || !slices.Contains(l.calls, "restore de") {
				t.Fatal(fail, l.calls)
			}
			if slices.Contains(l.calls, "pause-gen nl") && !slices.Contains(l.calls, "restore nl") {
				t.Fatal(fail, l.calls)
			}
			continue
		}
		l.drain = true
		if done, e := l.op.Retire(t.Context(), "controller", l); done || e != nil {
			t.Fatal(done, e)
		}
		l.drain = false
		if done, e := l.op.Retire(t.Context(), "controller", l); !done || e != nil || l.calls[len(l.calls)-1] != "detach nl" {
			t.Fatal(done, e, l.calls)
		}
	}
}
