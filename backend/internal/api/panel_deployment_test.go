package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marmot/internal/crypto"
	"marmot/internal/provision"
	_ "marmot/internal/transport/https"
)

type panelDeployment struct {
	*testDeployment
	fail     bool
	restored int
}

func (d *panelDeployment) Inspect(context.Context, provision.Host, provision.Operation) error {
	return nil
}
func (d *panelDeployment) Restore(context.Context, provision.Host, provision.Operation) error {
	d.restored++
	return nil
}
func (d *panelDeployment) Replace(context.Context, provision.Host, provision.Operation, []byte) error {
	if d.fail {
		return errors.New("offline")
	}
	return nil
}
func (d *panelDeployment) Due(context.Context, provision.Host, provision.Operation) (bool, error) {
	return d.fail, nil
}
func (d *panelDeployment) Stage(context.Context, provision.Host, provision.Operation, []byte) error {
	return errors.New("offline")
}
func (d *panelDeployment) Activate(context.Context, provision.Host, provision.Operation) error {
	return errors.New("unexpected activation")
}

func TestPanelDeploymentJournal(t *testing.T) {
	f := newFixture(t)
	s := f.srv
	ctx := t.Context()
	remote := &panelDeployment{testDeployment: &testDeployment{t: t, manager: s, ids: map[string]*crypto.Identity{}}}
	plan := provision.Plan{ID: "pair", Entries: []provision.Host{{ID: "entry", IP: "192.0.2.1", SSHPort: 22}}, Exits: []provision.Host{{ID: "exit", IP: "198.51.100.1", SSHPort: 22}}, ListenPort: 9000, TransportPort: 19000, TargetPort: 8443}
	v := &provision.Inventory{Binary: filepath.Join(f.dir, "binary"), Plans: []provision.Plan{plan}}
	deploy := func(content string) {
		t.Helper()
		if err := os.WriteFile(v.Binary, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		v.Digest = fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
	}
	deploy("before")
	s.bootstrap.remote = remote
	run := func(d provision.Deployment, upgrade bool, next *provision.Plan, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		s.runDeployment(w, httptest.NewRequest("POST", "/", nil), nil, v, plan, d, upgrade, next)
		if w.Code != want {
			t.Fatalf("got %d want %d", w.Code, want)
		}
		return w.Body.String()
	}
	if !strings.Contains(run(provision.Deployment{}, false, nil, 200), "ready") {
		t.Fatal("install")
	}
	groups, versions, err := s.deployed(ctx, v)
	if err != nil || versions[plan.ID] != v.Digest {
		t.Fatal("missing installed version", err)
	}
	d := groups[plan.ID]
	run(d, false, nil, 409)
	run(d, true, nil, 409)
	run(provision.Deployment{}, false, nil, 409)
	deploy("after")
	invalid := plan
	invalid.ID = "other"
	run(d, false, &invalid, 422)
	s.fleet.entries["entry"].seen = time.Now().Add(-24 * time.Hour)
	run(d, true, nil, 409)
	s.fleet.entries["entry"].seen = s.now()
	remote.fail = true
	if !strings.Contains(run(d, true, nil, 200), "upgrade") || remote.restored != 1 {
		t.Fatal("failed upgrade not restored")
	}
	if data, e := f.store.PendingDeployment(ctx); e != nil || len(data) > 0 {
		t.Fatal("journal not clear", e)
	}
	tracker := &pendingFleet{s: s}
	op := provision.Operation{Token: rand.Text(), Upgrade: true, Before: d, Target: v.Digest}
	if tracker.Begin(ctx, provision.Operation{}) == nil || tracker.Complete(ctx, op) == nil {
		t.Fatal("invalid transition")
	}
	if err = tracker.Begin(ctx, op); err != nil {
		t.Fatal(err)
	}
	if tracker.Healthy(ctx, provision.Host{ID: "unknown"}, d) == nil {
		t.Fatal("unregistered member")
	}
	for _, h := range d.Order() {
		check, cancel := context.WithTimeout(ctx, 5*time.Second)
		result := make(chan error, 1)
		go func() { result <- tracker.Healthy(check, h, d) }()
		for {
			s.fleet.mu.RLock()
			checking := s.fleet.entries[h.ID].checking
			s.fleet.mu.RUnlock()
			if checking || check.Err() != nil {
				break
			}
			time.Sleep(time.Millisecond)
		}
		err = remote.Start(check, h, op.Token)
		outcome := <-result
		cancel()
		if err != nil || outcome != nil {
			t.Fatal(err, outcome)
		}
	}
	if err = tracker.Complete(ctx, op); err != nil {
		t.Fatal(err)
	}
	empty := &provision.Inventory{}
	_, versions, err = s.deployed(ctx, empty)
	if err != nil || versions[plan.ID] != v.Digest || len(empty.Plans) != 1 {
		t.Fatal("not committed", err)
	}
	if err = s.renewGroups(ctx); err != nil {
		t.Fatal(err)
	}
	d.Plan.ExtraModes = []string{"https"}
	if err = d.Plan.Validate(f.node.Config().Node.ID); err != nil {
		t.Fatal(err)
	}
	remote.fail = false
	if err = s.renewOne(ctx, d); err != nil {
		t.Fatal(err)
	}
	remote.fail = true
	if err = s.renewOne(ctx, d); err == nil {
		t.Fatal("renewal succeeded while offline")
	}
	s.fleet.entries["exit"].seen = time.Time{}
	if err = s.renewOne(ctx, d); err == nil || !strings.Contains(err.Error(), "fresh") {
		t.Fatal(err)
	}
}
