package api

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/store"
	"marmot/internal/update"
)

const updatePath = "/api/v1/node/update"

type updateReply struct {
	Code    string             `json:"code"`
	Reason  string             `json:"reason"`
	Current string             `json:"current"`
	Result  update.PanelResult `json:"result"`
	Latest  string             `json:"latest"`
	Newer   bool               `json:"newer"`
	Backup  string             `json:"backup"`
	Queued  *bool              `json:"queued"`
}

type updateFixture struct {
	*fixture
	owner  *client
	queued []string
}

// newUpdateFixture is a server with an installed update helper whose state
// lives in a temporary directory.
func newUpdateFixture(t *testing.T) *updateFixture {
	t.Helper()
	if _, err := os.Stat("/.dockerenv"); err == nil {
		t.Skip("updates are refused inside a container")
	}
	t.Setenv("container", "")
	t.Setenv("MARMOT_UPDATE_HELPER", "1")
	f := &updateFixture{fixture: newFixture(t)}
	s := f.srv
	s.cfg.SignedUpdates = true
	s.cfg.Version = "v1.0.0"
	s.cfg.UpdateCheck = func(context.Context) (string, error) { return "v1.1.0", nil }
	s.cfg.UpdateBackup = func(path, dir, password string) (string, error) {
		if path != f.cfgPath || password != "backup-password" {
			return "", errors.New("unexpected")
		}
		return "pre-update.backup", nil
	}
	s.updater.dir = t.TempDir()
	s.updater.queue = func(root string, _ update.PanelResult, action string) error {
		if root != s.updater.dir {
			return errors.New("wrong directory")
		}
		f.queued = append(f.queued, action)
		return nil
	}
	f.setState(t, `{"generation":1,"state":"idle"}`)
	f.owner = f.login("root", ownerPassword)
	return f
}

func (f *updateFixture) setState(t *testing.T, raw string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.srv.updater.dir, "result"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *updateFixture) post(t *testing.T, c *client, body map[string]any, status int, code string) updateReply {
	t.Helper()
	var r updateReply
	if got := c.do("POST", updatePath, body, &r); got != status || r.Code != code {
		t.Fatalf("%v: %d %q, want %d %q", body, got, r.Code, status, code)
	}
	return r
}

func (f *updateFixture) backup(t *testing.T) {
	t.Helper()
	f.post(t, f.owner, map[string]any{"action": "check"}, 200, "")
	f.post(t, f.owner, map[string]any{"action": "backup", "password": "backup-password"}, 200, "")
}

func TestPanelUpdateStatus(t *testing.T) {
	f := newUpdateFixture(t)
	get := func() updateReply {
		t.Helper()
		var r updateReply
		if code := f.owner.do("GET", updatePath, nil, &r); code != 200 {
			t.Fatal(code)
		}
		return r
	}
	if r := get(); r.Reason != "" || r.Current != "v1.0.0" || r.Result.State != "idle" || r.Queued == nil || *r.Queued {
		t.Fatalf("%+v", r)
	}
	refused := func(reason string) {
		t.Helper()
		if r := get(); r.Reason != reason {
			t.Fatalf("reason %q, want %q", r.Reason, reason)
		}
		f.post(t, f.owner, map[string]any{"action": "check"}, 409, reason)
	}
	f.srv.cfg.SignedUpdates = false
	refused("no_key")
	f.srv.cfg.SignedUpdates = true
	t.Setenv("container", "podman")
	refused("container")
	t.Setenv("container", "")
	t.Setenv("MARMOT_UPDATE_HELPER", "")
	refused("no_helper")
	t.Setenv("MARMOT_UPDATE_HELPER", "1")
	f.setState(t, "{}")
	refused("no_helper")
}

func TestPanelUpdateCheckAndBackup(t *testing.T) {
	f := newUpdateFixture(t)
	before := len(auditActions(t, f.fixture))
	if r := f.post(t, f.owner, map[string]any{"action": "check"}, 200, ""); r.Latest != "v1.1.0" || !r.Newer {
		t.Fatalf("%+v", r)
	}
	f.srv.cfg.UpdateCheck = func(context.Context) (string, error) { return "v1.0.0", nil }
	if r := f.post(t, f.owner, map[string]any{"action": "check"}, 200, ""); r.Newer {
		t.Fatal("same version is not newer")
	}
	f.srv.cfg.UpdateCheck = func(context.Context) (string, error) { return "", errors.New("offline") }
	f.post(t, f.owner, map[string]any{"action": "check"}, 502, "release_unavailable")
	f.post(t, f.owner, map[string]any{"action": "backup", "password": "wrong-password"}, 422, "backup_failed")
	if r := f.post(t, f.owner, map[string]any{"action": "backup", "password": "backup-password"}, 200, ""); r.Backup != "pre-update.backup" {
		t.Fatalf("%+v", r)
	}
	f.post(t, f.owner, map[string]any{"action": "reboot"}, 422, "invalid_action")
	f.post(t, f.owner, map[string]any{"action": "check", "password": strings.Repeat("a", 9000)}, 413, "payload_too_large")
	// Only what succeeded is recorded.
	rows := auditActions(t, f.fixture)
	if got := strings.Join(rows[:len(rows)-before], " "); got != "update.backup update.check update.check" {
		t.Fatal(got)
	}
	// The password never reaches the log of actions.
	entries, _, err := f.store.ListAudit(t.Context(), 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(entries); strings.Contains(string(raw), "backup-password") {
		t.Fatal("password in the audit log")
	}
}

func TestPanelUpdateInstallNeedsAFreshOwnBackup(t *testing.T) {
	f := newUpdateFixture(t)
	install := map[string]any{"action": "install", "version": "v1.1.0", "confirm": true}
	f.post(t, f.owner, install, 409, "backup_required")
	f.backup(t)
	f.post(t, f.owner, map[string]any{"action": "install", "version": "v1.1.0"}, 409, "backup_required")
	f.addAdmin("second", ownerPassword, store.RoleOwner)
	f.post(t, f.login("second", ownerPassword), install, 409, "backup_required")
	f.setState(t, `{"generation":2,"state":"healthy"}`)
	f.post(t, f.owner, install, 409, "backup_required")
	f.backup(t)
	if _, _, err := f.srv.mutateConfig(func(c *config.Config) error { c.Telemetry.LogLevel = "debug"; return nil }); err != nil {
		t.Fatal(err)
	}
	f.post(t, f.owner, install, 409, "backup_required")
	f.backup(t)
	f.post(t, f.owner, map[string]any{"action": "install", "version": "v2.0.0", "confirm": true}, 409, "release_changed")
	if len(f.queued) != 0 {
		t.Fatal("queued a refused request:", f.queued)
	}
	r := f.post(t, f.owner, install, 200, "")
	if r.Queued == nil || !*r.Queued || strings.Join(f.queued, ",") != "install v1.1.0" {
		t.Fatal(r.Queued, f.queued)
	}
	if rows := auditActions(t, f.fixture); rows[0] != "update.install" {
		t.Fatal(rows[0])
	}
	// The backup is used up.
	f.post(t, f.owner, install, 409, "backup_required")
}

func TestPanelUpdateRollback(t *testing.T) {
	f := newUpdateFixture(t)
	rollback := map[string]any{"action": "rollback", "confirm": true}
	f.backup(t)
	f.post(t, f.owner, rollback, 409, "no_previous")
	f.setState(t, `{"generation":3,"state":"healthy","previous":"v0.9.0"}`)
	f.backup(t)
	queue := f.srv.updater.queue
	f.srv.updater.queue = func(string, update.PanelResult, string) error { return errors.New("busy") }
	f.post(t, f.owner, rollback, 409, "unavailable")
	f.srv.updater.queue = queue
	f.post(t, f.owner, rollback, 200, "")
	if strings.Join(f.queued, ",") != "rollback" {
		t.Fatal(f.queued)
	}
}

// A release check may take 25 s; the page must not hang with it.
func TestPanelUpdateStatusDoesNotWaitForAReleaseCheck(t *testing.T) {
	f := newUpdateFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	f.srv.cfg.UpdateCheck = func(context.Context) (string, error) {
		close(entered)
		<-release
		return "v1.1.0", nil
	}
	checked := make(chan int, 1)
	checker := f.login("root", ownerPassword)
	go func() { checked <- checker.do("POST", updatePath, map[string]any{"action": "check"}, nil) }()
	<-entered
	defer func() {
		close(release)
		if code := <-checked; code != 200 {
			t.Error("check", code)
		}
	}()
	f.owner.hc.Timeout = 3 * time.Second
	var r updateReply
	if code := f.owner.do("GET", updatePath, nil, &r); code != 200 || r.Current != "v1.0.0" {
		t.Fatal(code, r)
	}
}
