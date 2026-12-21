package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/provision"
	"marmot/internal/store"
)

type testDeployment struct {
	t       *testing.T
	manager *Server
	ids     map[string]*crypto.Identity
	calls   int
}

func (d *testDeployment) Check(context.Context, provision.Host) error { d.calls++; return nil }
func (d *testDeployment) Prepare(_ context.Context, h provision.Host, _ string, _ []byte) (string, error) {
	id, err := crypto.GenerateIdentity()
	if err != nil {
		return "", err
	}
	d.ids[h.ID] = id
	return config.FormatPublicKey(id.PublicKey()), nil
}
func (d *testDeployment) Configure(_ context.Context, _ provision.Host, _ string, b []byte) error {
	_, err := config.Parse(b)
	return err
}
func (d *testDeployment) Start(_ context.Context, h provision.Host, _ string) error {
	f := d.manager.fleet
	f.mu.RLock()
	nonce := f.entries[h.ID].nonce
	f.mu.RUnlock()
	now := d.manager.now()
	r := fleetReport{ID: h.ID, At: now.Unix(), Running: true, Connected: 1, Sessions: 2, Tunnels: 1, Ready: 1, Challenge: nonce}
	sig := d.ids[h.ID].Sign(r.message())
	if !f.accept(signedReport{Report: r, Signature: sig}, now) {
		d.t.Error("signed report refused")
	}
	return nil
}
func (d *testDeployment) Rollback(context.Context, provision.Host, string) error {
	d.t.Error("unexpected rollback")
	return nil
}

func TestMultipleLanesCannotMaskMissingPeer(t *testing.T) {
	m := newFixture(t)
	p := pendingFleet{s: m.srv}
	plan := provision.Plan{Entries: []provision.Host{{ID: "in"}}, Exits: []provision.Host{{ID: "main"}, {ID: "backup"}}}
	keys := map[string]string{}
	for _, id := range []string{"in", "main", "backup"} {
		key, err := crypto.GenerateIdentity()
		if err != nil {
			t.Fatal(err)
		}
		keys[id] = config.FormatPublicKey(key.PublicKey())
	}
	if err := p.Reserve(keys); err != nil {
		t.Fatal(err)
	}
	defer p.Release()
	f := m.srv.fleet
	if rows, _ := f.views(m.srv.now()); len(rows) != 0 {
		t.Fatal("uncommitted identities visible")
	}
	f.mu.Lock()
	for _, e := range f.entries {
		e.seen = m.srv.now()
		e.report = &fleetReport{Running: true, Sessions: 2, Connected: 1, Tunnels: 1, Ready: 1}
	}
	f.mu.Unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := p.Commit(ctx, plan); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("incomplete group: %v", err)
	}
	if rows, err := m.store.FleetKeys(t.Context()); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	f.mu.Lock()
	f.entries["in"].report.Connected = 2
	exit := plan.Exits[0].ID
	f.entries[exit].report.Ready = 0
	f.mu.Unlock()
	degraded, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	if err := p.Commit(degraded, plan); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unready exit accepted: %v", err)
	}
	f.mu.Lock()
	f.entries[exit].report.Ready = 1
	f.mu.Unlock()
	if err := p.Commit(t.Context(), plan); err != nil {
		t.Fatal(err)
	}
}

func TestBootstrapOwnerAndEnrollment(t *testing.T) {
	m := newFixture(t)
	m.addAdmin("reader", ownerPassword, store.RoleViewer)
	path := "/api/v1/fleet/bootstrap"
	bin := filepath.Join(t.TempDir(), "marmot")
	if err := os.WriteFile(bin, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	plan := provision.Plan{ID: "pair", Entries: []provision.Host{{ID: "entry", IP: "192.0.2.1", SSHPort: 22}}, Exits: []provision.Host{{ID: "exit", IP: "198.51.100.1", SSHPort: 22}}, ListenPort: 9000, TransportPort: 19000, TargetPort: 8443}
	d := &testDeployment{t: t, manager: m.srv, ids: map[string]*crypto.Identity{}}
	m.srv.bootstrap.inventory = &provision.Inventory{Plans: []provision.Plan{plan}, Revision: "review", Binary: bin, Digest: fmt.Sprintf("%x", sha256.Sum256([]byte("test")))}
	m.srv.bootstrap.remote = d
	body := map[string]string{"id": "pair", "revision": "review"}
	if code := m.login("root", ownerPassword).do("POST", path, body, nil); code != 403 {
		t.Fatal(code)
	}
	tls := httptest.NewTLSServer(m.srv.Handler())
	defer tls.Close()
	login := func(user string) *client {
		c := m.anon()
		cp := *m
		cp.ts = tls
		c.f = &cp
		c.hc.Transport = tls.Client().Transport
		var me meView
		if code := c.do("POST", "/api/v1/auth/login", loginRequest{Username: user, Password: ownerPassword}, &me); code != 200 {
			t.Fatal(code)
		}
		c.csrf = me.CSRFToken
		return c
	}
	reader := login("reader")
	for _, verb := range []string{"GET", "POST", "PUT"} {
		if code := reader.do(verb, path, nil, nil); code != 403 {
			t.Fatal(code)
		}
	}
	owner := login("root")
	var review struct {
		Revision string
		Widths   map[string]int
		Plans    []provision.Plan
	}
	if code := owner.do(http.MethodGet, path, nil, &review); code != 200 || len(review.Plans) != 1 || review.Revision != "review" {
		t.Fatal(code, review)
	}
	draft := plan
	draft.ID = "custom"
	draft.ExtraModes = []string{"tls"}
	draft.Entries = []provision.Host{{ID: "entry", IP: "192.0.2.1", SSHPort: 22, DataIPs: []string{"192.0.2.10", "192.0.2.11"}, Lanes: &provision.LanePolicy{Active: 3, Warm: 1, Ready: 1, Adaptive: true}}}
	change := map[string]any{"revision": "review", "plan": draft}
	if code := owner.do("PUT", path, change, nil); code != 204 {
		t.Fatal(code)
	}
	if code := owner.do("PUT", path, change, nil); code != 409 {
		t.Fatal(code)
	}
	if code := owner.do("GET", path, nil, &review); code != 200 || len(review.Plans) != 2 || review.Revision == "review" {
		t.Fatal(code, review)
	}
	if review.Widths[draft.ID] != 3 || review.Plans[1].Entries[0].Lanes == nil || len(review.Plans[1].Entries[0].DataIPs) != 2 {
		t.Fatal("lost path settings")
	}
	change["revision"] = review.Revision
	change["delete"] = true
	if code := owner.do("PUT", path, change, nil); code != 204 {
		t.Fatal(code)
	}
	change["revision"] = "review"
	change["delete"] = false
	change["plan"] = plan
	if code := owner.do("PUT", path, change, nil); code != 409 {
		t.Fatal(code)
	}
	body["revision"] = "stale"
	if code := owner.do("POST", path, body, nil); code != 409 {
		t.Fatal(code)
	}
	body["revision"] = "review"
	body["command"] = "not allowed"
	if code := owner.do("POST", path, body, nil); code != 400 || d.calls != 0 {
		t.Fatal(code)
	}
	delete(body, "command")
	var result provision.Result
	if code := owner.do("POST", path, body, &result); code != 200 || result.Stage != "ready" {
		t.Fatalf("HTTP %d: %+v", code, result)
	}
	keys, err := m.store.FleetKeys(t.Context())
	if err != nil || len(keys) != 2 {
		t.Fatal(keys, err)
	}
	if code := owner.do("POST", path, body, nil); code != 409 || d.calls != 2 {
		t.Fatal(code, d.calls)
	}
}

type recoveryRemote struct {
	*testDeployment
	failed   bool
	restored []string
}

func (d *recoveryRemote) Rollback(_ context.Context, h provision.Host, _ string) error {
	d.restored = append(d.restored, h.ID)
	if d.failed && h.ID == "entry" {
		return errors.New("offline")
	}
	return nil
}
func TestControllerReplaysUnfinishedInstall(t *testing.T) {
	m := newFixture(t)
	d := &recoveryRemote{failed: true}
	p := provision.Plan{ID: "link", Entries: []provision.Host{{ID: "entry", IP: "192.0.2.1", SSHPort: 22}}, Exits: []provision.Host{{ID: "exit", IP: "198.51.100.1", SSHPort: 22}}, ListenPort: 9000, TransportPort: 19000, TargetPort: 8443}
	op := provision.Operation{Token: rand.Text(), Target: strings.Repeat("a", 64)}
	op.Before = provision.Deployment{Plan: p, Attempt: op.Token, Digest: op.Target}
	tracker := pendingFleet{s: m.srv}
	if err := tracker.Begin(t.Context(), op); err != nil {
		t.Fatal(err)
	}
	// Recreate the server-side worker with no in-memory state from the request.
	next := &Server{cfg: m.srv.cfg}
	next.bootstrap.remote = d
	if err := next.recoverDeployment(t.Context()); err == nil {
		t.Fatal("unconfirmed rollback forgotten")
	}
	if err := tracker.Begin(t.Context(), op); err == nil {
		t.Fatal("journal overwritten")
	}
	d.failed = false
	if err := next.recoverDeployment(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := next.recoverDeployment(t.Context()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(d.restored, ",") != "entry,exit,entry,exit" {
		t.Fatal(d.restored)
	}
	data, err := m.store.PendingDeployment(t.Context())
	if err != nil || len(data) > 0 {
		t.Fatal(err)
	}
}
