package api

import (
	"net"
	"os"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/store"
)

func TestRestartScheduleDST(t *testing.T) {
	for _, test := range []struct{ now, clock, want string }{
		{"2026-03-08T05:10:00Z", "02:30", "2026-03-08T07:00:00Z"},
		{"2026-11-01T04:10:00Z", "01:30", "2026-11-01T05:30:00Z"},
		{"2026-11-01T05:31:00Z", "01:30", "2026-11-02T06:30:00Z"}} {
		now, _ := time.Parse(time.RFC3339, test.now)
		j := restartJob{Daily: test.clock, Zone: "America/New_York"}
		if !j.valid() || j.next(now).Format(time.RFC3339) != test.want {
			t.Fatal(j.next(now))
		}
	}
}
func TestSupervisedRestart(t *testing.T) {
	f := newFixture(t)
	o := f.login("root", ownerPassword)
	p := "/api/v1/node/restart"
	yes := map[string]bool{"confirm": true}
	if o.do("POST", p, yes, nil) != 409 {
		t.Fatal("missing supervisor")
	}
	for _, role := range []store.Role{store.RoleViewer, store.RoleOperator} {
		f.addAdmin(string(role), ownerPassword, role)
		c := f.login(string(role), ownerPassword)
		if c.do("GET", p, nil, nil) != 403 || c.do("POST", p, yes, nil) != 403 {
			t.Fatal("owner required")
		}
	}
	done := make(chan bool, 1)
	f.srv.cfg.Restart = func() { done <- true }
	f.srv.accessDeadline = time.Now().Add(time.Minute)
	if o.do("POST", p, yes, nil) != 409 {
		t.Fatal("access pending")
	}
	f.srv.accessDeadline = time.Time{}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	raw, _ := os.ReadFile(f.cfgPath)
	for _, field := range []string{"listen", "metrics_listen", "data_dir"} {
		cur, _ := config.Parse(raw)
		switch field {
		case "listen":
			cur.Config.API.Listen = ln.Addr().String()
		case "metrics_listen":
			cur.Config.Telemetry.MetricsListen = ln.Addr().String()
		case "data_dir":
			cur.Config.API.DataDir = f.dir + "/absent"
		}
		data, _ := config.Marshal(cur.Config)
		_ = os.WriteFile(f.cfgPath, data, 0600)
		if got := o.do("POST", p, yes, nil); got != 422 {
			t.Fatal(field, got)
		}
	}
	_ = os.WriteFile(f.cfgPath, raw, 0600)
	if got := o.do("POST", p, map[string]bool{"confirm": false}, nil); got != 200 {
		t.Fatal("preview", got)
	}
	if o.do("POST", p, yes, nil) != 200 {
		t.Fatal("confirm")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("no exit signal")
	}
}
func TestScheduledTunnelCycle(t *testing.T) {
	f, c, body, _ := qaTunnel(t)
	qaRequest(t, c, "POST", "", body, "", 201)
	p := "/api/v1/tunnels/test-tun/restart"
	input := map[string]any{"hours": 1, "confirm": true}
	now := time.Now()
	f.srv.now = func() time.Time { return now }
	before := qaRevision(t, f)
	for _, role := range []store.Role{store.RoleViewer, store.RoleOperator} {
		f.addAdmin(string(role), ownerPassword, role)
		cl := f.login(string(role), ownerPassword)
		want := 200
		if role == store.RoleViewer {
			want = 403
		}
		if cl.do("GET", p, nil, nil) != 200 || cl.do("PUT", p, input, nil) != want || cl.do("POST", p, input, nil) != want {
			t.Fatal(role)
		}
	}
	if c.do("PUT", p, input, nil) != 200 {
		t.Fatal("schedule")
	}
	gen := f.node.Tunnels()[0].Generation
	now = now.Add(time.Hour)
	f.srv.due(now)
	if f.node.Tunnels()[0].Generation <= gen || qaRevision(t, f) != before {
		t.Fatal("runtime cycle")
	}
	_ = f.node.StopTunnel("test-tun")
	now = now.Add(time.Hour)
	f.srv.due(now)
	if f.node.Tunnels()[0].Enabled || c.do("POST", p, input, nil) != 409 {
		t.Fatal("disabled tunnel changed")
	}
	now = now.Add(8 * time.Hour)
	f.srv.initRestarts()
	if !f.srv.restarts.jobs["test-tun"].Next.After(now) {
		t.Fatal("offline catchup")
	}
}

func TestSetupRestartWarning(t *testing.T) {
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	f.srv.cfg.Restart = func() {}
	raw, _ := os.ReadFile(f.cfgPath)
	parsed, _ := config.Parse(raw)
	cfg := parsed.Config
	cfg.API.Listen = "0.0.0.0:7443"
	cfg.API.TLSKey = ""
	cfg.API.TLSCert = ""
	data, err := config.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(f.cfgPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	req := map[string]bool{"confirm": false}
	var result struct{ Insecure bool }
	if got := owner.do("POST", "/api/v1/node/restart", req, &result); got != 422 {
		t.Fatal("changed public listen", got)
	}
	f.srv.restarts.running = cfg.API
	if got := owner.do("POST", "/api/v1/node/restart", req, &result); got != 200 || !result.Insecure {
		t.Fatal("setup restart", got, result)
	}
	f.srv.restarts.running.TLSCert = "previous.crt"
	if got := owner.do("POST", "/api/v1/node/restart", req, nil); got != 422 {
		t.Fatal("TLS downgrade", got)
	}
}

func TestRestartQueue(t *testing.T) {
	f, c, body, _ := qaTunnel(t)
	qaRequest(t, c, "POST", "", body, "", 201)
	b := &f.srv.restarts
	now := time.Now()
	for _, id := range []string{"z", "a", "test-tun"} {
		b.jobs[id] = restartJob{Next: now, Hours: 1}
	}
	f.srv.due(now)
	if b.jobs["a"].Result != "skipped" || b.jobs["z"].Result != "" {
		t.Fatal("wrong order")
	}
	f.srv.due(now.Add(time.Second))
	if b.jobs["test-tun"].Result != "started" {
		t.Fatal("not restarted")
	}
	f.srv.due(now.Add(2 * time.Second))
	if b.jobs["z"].Result != "" {
		t.Fatal("did not await readiness")
	}
	f.srv.due(now.Add(62 * time.Second))
	if b.jobs["z"].Result != "skipped" {
		t.Fatal("failed to resume")
	}
}

// A tunnel that keeps failing to start waits for its retry time without
// holding back the other schedules.
func TestFailingTunnelDoesNotBlockOtherSchedules(t *testing.T) {
	f, c, body, _ := qaTunnel(t)
	qaRequest(t, c, "POST", "", body, "", 201)
	b := &f.srv.restarts
	now := time.Now()
	wait := now.Add(time.Minute)
	// "gone" was never on this node, so running its schedule records "skipped".
	b.jobs["test-tun"] = restartJob{Hours: 1, Next: now.Add(-time.Hour), Retry: 3, RetryAt: wait}
	b.jobs["gone"] = restartJob{Hours: 1, Next: now}
	f.srv.due(now)
	if got := b.jobs["gone"].Result; got != "skipped" {
		t.Fatalf("other schedule not run while a retry waits: %q", got)
	}
	// The waiting tunnel's own past schedule does not bypass its delay.
	f.srv.due(now.Add(time.Second))
	if j := b.jobs["test-tun"]; j.Result != "" || j.Retry != 3 || !j.RetryAt.Equal(wait) {
		t.Fatalf("retried early: %+v", j)
	}
	// A retry that is due goes before a schedule that is due.
	b.jobs["gone"] = restartJob{Hours: 1, Next: wait}
	f.srv.due(wait)
	if j := b.jobs["test-tun"]; j.Result != "started" || j.Retry != 0 || !j.RetryAt.IsZero() {
		t.Fatalf("due retry: %+v", j)
	}
	if got := b.jobs["gone"].Result; got != "" {
		t.Fatalf("two cycles in one pass: %q", got)
	}
}
