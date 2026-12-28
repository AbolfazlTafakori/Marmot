package api

import (
	"fmt"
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

// restartTunnels adds real tunnels named ids, each with a port of its own, and
// returns a function that stops one and takes its port, so that it cannot
// start again until the returned release is called.
func restartTunnels(t *testing.T, ids ...string) (*fixture, func(id string) (release func())) {
	t.Helper()
	f, c, body, _ := qaTunnel(t)
	ports := map[string]uint16{}
	for _, id := range ids {
		ports[id] = freePort(t)
		body["id"], body["name"] = id, id
		body["services"].([]map[string]any)[0]["port"] = ports[id]
		qaRequest(t, c, "POST", "", body, "", 201)
	}
	return f, func(id string) func() {
		t.Helper()
		if err := f.node.StopTunnel(id); err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", ports[id]))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		return func() { _ = ln.Close() }
	}
}

func generation(t *testing.T, f *fixture, id string) uint64 {
	t.Helper()
	for _, v := range f.node.Tunnels() {
		if v.ID == id {
			return v.Generation
		}
	}
	t.Fatal("no tunnel", id)
	return 0
}

// One tunnel that cannot start must not hold back the other schedules; two
// point at a shared fault, and then no further tunnel is taken down.
func TestRetryingTunnelsAndOtherSchedules(t *testing.T) {
	f, block := restartTunnels(t, "one", "two", "web")
	b := &f.srv.restarts
	release := block("one")
	block("two")
	// The times are apart by more than the minute a restart waits for readiness.
	start := time.Now()
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }
	later := at(1000)
	b.jobs["one"] = restartJob{Hours: 1, Next: at(-60), Retry: 1, RetryAt: at(0)}
	f.srv.due(at(0))
	if j := b.jobs["one"]; j.Result != "retrying" || j.Retry != 2 {
		t.Fatalf("real failing start: %+v", j)
	}
	b.jobs["one"] = restartJob{Hours: 1, Next: at(-60), Retry: 2, RetryAt: later}

	b.jobs["web"] = restartJob{Hours: 1, Next: at(2)}
	before := generation(t, f, "web")
	f.srv.due(at(2))
	if generation(t, f, "web") == before || b.jobs["web"].Result != "started" {
		t.Fatalf("one retrying tunnel blocked the others: %+v", b.jobs["web"])
	}

	b.jobs["two"] = restartJob{Hours: 1, Next: at(-60), Retry: 1, RetryAt: at(4)}
	b.jobs["web"] = restartJob{Hours: 1, Next: at(4)}
	before = generation(t, f, "web")
	f.srv.due(at(4)) // the due retry of "two" goes first and fails again
	two := b.jobs["two"]
	two.RetryAt = later
	b.jobs["two"] = two
	f.srv.due(at(6))
	if b.jobs["two"].Retry != 2 || generation(t, f, "web") != before || !b.jobs["web"].Next.Equal(at(4)) {
		t.Fatalf("a third tunnel was taken down: two %+v web %+v", b.jobs["two"], b.jobs["web"])
	}

	// "one" recovers. Its own schedule passed meanwhile and is not made up.
	release()
	recovered := b.jobs["one"]
	recovered.RetryAt = at(8)
	b.jobs["one"] = recovered
	f.srv.due(at(8))
	if j := b.jobs["one"]; j.Result != "started" || j.Retry != 0 || !j.Next.Equal(at(68).UTC()) {
		t.Fatalf("recovery: %+v", j)
	}
	first := generation(t, f, "one")
	f.srv.due(at(10))
	if generation(t, f, "one") != first {
		t.Error("restarted again right after recovering")
	}
	// With one still retrying, the waiting schedule has run.
	if b.jobs["web"].Result != "started" {
		t.Errorf("schedules did not resume: %+v", b.jobs["web"])
	}
}
