package api

import (
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/store"
)

func sharedFixtures(t *testing.T) (*fixture, *fixture, sharedOwner, sharedSpec, sharedGrant) {
	t.Helper()
	a, b := namedFixture(t, "iran-01"), namedFixture(t, "abroad-01")
	addr := freePort(t)
	for _, f := range []*fixture{b, a} {
		other := a
		if f == a {
			other = b
		}
		_, _, err := f.srv.mutateConfig(func(c *config.Config) error {
			p := config.Peer{ID: other.node.Config().Node.ID, PublicKey: config.FormatPublicKey(other.node.PublicKey()), IPv4Pool: []string{"127.0.0.1"}, Weight: 1}
			if f == a {
				p.Endpoints = []config.Endpoint{{Transport: "tcp", Direction: "outbound", Ports: []uint16{addr}}}
			} else {
				c.TransportListen = append(c.TransportListen, config.TransportListen{Transport: "tcp", Port: addr})
			}
			c.Peers = []config.Peer{p}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	o := sharedOwner{"abroad-01", config.FormatPublicKey(b.node.PublicKey()), false}
	p := sharedSpec{Op: "create", ID: "example", Port: freePort(t), Target: freePort(t), Protocol: "tcp"}
	g := sharedGrant{Enabled: true, ID: p.ID, Low: 1024, High: 65535, Target: p.Target}
	until := time.Now().Add(8 * time.Second)
	for {
		res := a.srv.sharedRemote(t.Context(), o, sharedMsg{Action: "probe"})
		if res.Code == "denied" {
			break
		}
		if time.Now().After(until) {
			t.Fatal("probe", res.Code)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if b.login("root", ownerPassword).do("PUT", "/api/v1/peers/iran-01/shared", g, nil) != 200 {
		t.Fatal("permission")
	}
	return a, b, o, p, g
}
func TestSharedTunnel(t *testing.T) {
	a, b, o, p, _ := sharedFixtures(t)
	c := a.login("root", ownerPassword)
	c.hc.Timeout = 45 * time.Second
	path := "/api/v1/peers/" + o.Peer + "/shared"
	remote := freePort(t)
	for _, op := range []string{"create", "edit", "delete"} {
		p.Op = op
		if op == "edit" {
			p.Port = freePort(t)
		}
		var preview, done sharedReport
		if code := c.do("POST", path, sharedRequest{sharedMsg{Action: "preview", Spec: p}, remote}, &preview); code != 200 {
			t.Fatal(op, code, preview.Local.Code, preview.Remote.Code)
		}
		m := sharedMsg{Action: "apply", Token: preview.Token}
		if code := c.do("POST", path, m, &done); code != 200 || done.Local.Code != "committed" || done.Remote.Code != "committed" {
			t.Fatal(op, code, done.Local.Code, done.Remote.Code)
		}
		if code := c.do("POST", path, m, &done); code != 200 {
			t.Fatal("repeat", code)
		}
		for _, f := range []*fixture{a, b} {
			if (len(f.node.Config().Tunnels) == 0) != (op == "delete") {
				t.Fatal("state")
			}
		}
	}
}
func TestSharedRoles(t *testing.T) {
	a := newFixture(t)
	owner := a.login("root", ownerPassword)
	peer := qaPeer(t, owner)
	path := "/api/v1/peers/" + peer.ID + "/shared"
	for _, role := range []store.Role{store.RoleViewer, store.RoleOperator, store.RoleOwner} {
		a.addAdmin(string(role), ownerPassword, role)
		c := a.login(string(role), ownerPassword)
		for _, method := range []string{"GET", "PUT", "POST"} {
			code := c.do(method, path, map[string]any{"enabled": false}, nil)
			if (code == 403) != (role == store.RoleViewer || method == "PUT" && role != store.RoleOwner) {
				t.Fatal(role, method, code)
			}
		}
	}
}
func TestSharedBoundaries(t *testing.T) {
	a, b, o, p, g := sharedFixtures(t)
	ctx := t.Context()
	token := randomToken(24)
	for _, key := range []string{"api", "security", "admins", "alerts", "socks5", "listeners", "log", "toml", "command", "file", "peer", "member", "host", "password", "unknown"} {
		raw := []byte(`{"action":"probe","` + key + `":"x"}`)
		out, code := a.node.SharedExchange(ctx, o.Peer, o.Key, raw)
		if code != "" || !strings.Contains(string(out), "invalid") {
			t.Fatal("unexpected field", key, code)
		}
	}
	if _, code := a.node.SharedExchange(ctx, o.Peer, o.Key, make([]byte, 8192)); code == "" {
		t.Fatal("size")
	}
	for _, bad := range []sharedSpec{{Op: "create", ID: "other", Port: p.Port, Target: p.Target, Protocol: "tcp"}, {Op: "create", ID: p.ID, Port: p.Port, Target: 22, Protocol: "tcp"}, {Op: "create", ID: p.ID, Port: 22, Target: p.Target, Protocol: "tcp"}, {Op: "edit", ID: p.ID, Port: p.Port, Target: p.Target, Protocol: "tcp"}, {Op: "delete", ID: p.ID, Port: p.Port, Target: p.Target, Protocol: "tcp"}, {Op: "create", ID: p.ID, Port: p.Port, Target: p.Target, Protocol: "socks5"}, {Op: "shell", ID: p.ID, Port: p.Port, Target: p.Target, Protocol: "tcp"}} {
		if a.srv.sharedRemote(ctx, o, sharedMsg{"preview", bad, token}).Code == "preview" {
			t.Fatal("allowed", bad)
		}
	}
	g.Low = p.Port
	g.High = p.Port
	if _, e := b.srv.sharedGrant("iran-01", config.FormatPublicKey(a.node.PublicKey()), &g); e != "" {
		t.Fatal(e)
	}
	outside := p
	outside.Port = freePort(t)
	if a.srv.sharedRemote(ctx, o, sharedMsg{"preview", outside, token}).Code != "denied" {
		t.Fatal("range")
	}
	if b.srv.sharedStep(sharedOwner{"iran-01", "other", true}, sharedMsg{Action: "probe"}).Code != "identity" {
		t.Fatal("key")
	}
	for i := 0; i < 60; i++ {
		if a.srv.sharedRemote(ctx, o, sharedMsg{Action: "probe"}).Code == "limited" {
			return
		}
	}
	t.Fatal("rate")
}

func TestSharedInterrupted(t *testing.T) {
	t.Run("remote commit with local cancellation", func(t *testing.T) {
		a, b, o, p, _ := sharedFixtures(t)
		ctx := t.Context()
		r, status := a.srv.sharedRun(ctx, o, sharedMsg{Action: "preview", Spec: p}, freePort(t))
		if status != 200 {
			t.Fatal(status)
		}
		b.node.SetSharedHandler(func(id, key string, raw []byte) []byte {
			reply := b.srv.sharedIncoming(id, key, raw)
			if strings.Contains(string(raw), "commit") && strings.Contains(string(reply), "committed") {
				a.srv.sharedStep(o, sharedMsg{Action: "abort", Token: r.Token})
			}
			return reply
		})
		out, code := a.srv.sharedRun(ctx, o, sharedMsg{Action: "apply", Token: r.Token})
		if code != 409 || out.Remote.Code != "committed" || out.Local.Code == "committed" || len(a.node.Config().Tunnels) != 0 || len(b.node.Config().Tunnels) != 1 {
			t.Fatal("split", code, out.Local.Code, out.Remote.Code)
		}
	})

	a, b, o, p, _ := sharedFixtures(t)
	ctx := t.Context()
	preview := func() string {
		t.Helper()
		r, code := a.srv.sharedRun(ctx, o, sharedMsg{Action: "preview", Spec: p}, freePort(t))
		if code != 200 {
			t.Fatal("preview", r.Local.Code, r.Remote.Code)
		}
		return r.Token
	}
	appendConfig := func(f *fixture, suffix string) {
		raw, err := os.ReadFile(f.cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if err = writeFileAtomic(f.cfgPath, append(raw, []byte(suffix)...)); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []*fixture{b, a} {
		token := preview()
		appendConfig(f, "\n# concurrent edit\n")
		report, code := a.srv.sharedRun(ctx, o, sharedMsg{Action: "apply", Token: token})
		if code != 409 || report.Local.Code != "stale" && report.Remote.Code != "stale" {
			t.Fatal(code, report.Local.Code, report.Remote.Code)
		}
		if len(a.node.Config().Tunnels)+len(b.node.Config().Tunnels) != 0 {
			t.Fatal("leaked change")
		}
	}
	token := preview()
	prepare := sharedMsg{Action: "prepare", Token: token}
	if a.srv.sharedRemote(ctx, o, prepare).Code != "prepared" {
		t.Fatal("remote prepare")
	}
	if _, err := b.srv.sharedGrant("iran-01", config.FormatPublicKey(a.node.PublicKey()), &sharedGrant{}); err != "" {
		t.Fatal(err)
	}
	if len(b.node.Config().Tunnels) > 0 || a.srv.sharedRemote(ctx, o, sharedMsg{Action: "commit", Token: token}).Code != "denied" {
		t.Fatal("revoke")
	}
}

func TestSharedRestart(t *testing.T) {
	if exe := os.Getenv("TEST_SHARED_BINARY"); exe != "" {
		t.Run("independent startup", func(t *testing.T) {
			a, b, o, p, _ := sharedFixtures(t)
			ctx := t.Context()
			r, status := a.srv.sharedRun(ctx, o, sharedMsg{Action: "preview", Spec: p}, freePort(t))
			if status != 200 {
				t.Fatal(status)
			}
			m := sharedMsg{Action: "prepare", Token: r.Token}
			if a.srv.sharedStep(o, m).Code != "prepared" || a.srv.sharedRemote(ctx, o, m).Code != "prepared" {
				t.Fatal("prepare")
			}
			for _, f := range []*fixture{a, b} {
				f.ts.Close()
				if e := f.node.Stop(); e != nil {
					t.Fatal(e)
				}
				if e := f.store.Close(); e != nil {
					t.Fatal(e)
				}
				state, e := sharedLoad(f.cfgPath)
				if e != nil || state.Pending == nil {
					t.Fatal("missing journal")
				}
			}
			for _, f := range []*fixture{b, a} {
				cmd := exec.CommandContext(ctx, exe, "run", "-config", f.cfgPath)
				cmd.Dir = f.dir
				for _, item := range os.Environ() {
					if !strings.HasPrefix(strings.ToUpper(item), "MARMOT_") {
						cmd.Env = append(cmd.Env, item)
					}
				}
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
				deadline := time.Now().Add(10 * time.Second)
				hc := http.Client{Timeout: time.Second}
				for {
					response, err := hc.Get("http://" + f.node.Config().API.Listen + "/api/v1/auth/me")
					if err == nil {
						response.Body.Close()
						if response.StatusCode == 401 || response.StatusCode == 403 {
							break
						}
					}
					if time.Now().After(deadline) {
						t.Fatal("panel not ready")
					}
					time.Sleep(100 * time.Millisecond)
				}
				loaded, err := config.LoadFile(f.cfgPath)
				state, e := sharedLoad(f.cfgPath)
				if err != nil || e != nil || state.Pending != nil || len(loaded.Config.Tunnels) != 0 {
					t.Fatal("recovery")
				}
				t.Log("verified restart", loaded.Config.Node.ID)
			}
		})
	}

	a, b, o, p, _ := sharedFixtures(t)
	ctx := t.Context()
	r, status := a.srv.sharedRun(ctx, o, sharedMsg{Action: "preview", Spec: p}, freePort(t))
	if status != 200 {
		t.Fatal(r.Local.Code, r.Remote.Code)
	}
	m := sharedMsg{Action: "prepare", Token: r.Token}
	if a.srv.sharedStep(o, m).Code != "prepared" || a.srv.sharedRemote(ctx, o, m).Code != "prepared" {
		t.Fatal("prepare")
	}
	for _, f := range []*fixture{b, a} {
		if err := f.node.Stop(); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.srv.readConfigFile(); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(f.cfgPath)
		doc, _ := readTree(data)
		asTable(doc["api"])["base_path"] = "/retained"
		raw, _ := encodeTree(doc)
		if err := writeFileAtomic(f.cfgPath, raw); err != nil {
			t.Fatal(err)
		}
		if ok, err := RecoverConfigFile(f.cfgPath); !ok || err != nil {
			t.Fatal(ok, err)
		}
		loaded, err := config.LoadFile(f.cfgPath)
		if err != nil || len(loaded.Config.Tunnels) > 0 || loaded.Config.API.BasePath != "/retained" {
			t.Fatal("unsafe recovery", err)
		}
		if ok, err := RecoverConfigFile(f.cfgPath); ok || err != nil {
			t.Fatal("repeat")
		}
	}
}
func TestSharedSessionLoss(t *testing.T) {
	a, b, o, p, _ := sharedFixtures(t)
	ctx := t.Context()
	r, status := a.srv.sharedRun(ctx, o, sharedMsg{Action: "preview", Spec: p}, freePort(t))
	if status != 200 {
		t.Fatal(r.Local.Code, r.Remote.Code)
	}
	m := sharedMsg{Action: "prepare", Token: r.Token}
	if a.srv.sharedStep(o, m).Code != "prepared" || a.srv.sharedRemote(ctx, o, m).Code != "prepared" {
		t.Fatal("prepare")
	}
	if err := b.node.Stop(); err != nil {
		t.Fatal(err)
	}
	if a.srv.sharedRemote(ctx, o, sharedMsg{Action: "commit", Token: r.Token}).Code == "committed" {
		t.Fatal("lost session reported success")
	}
	deadline := time.Now().Add(51 * time.Second)
	for time.Now().Before(deadline) {
		if len(a.node.Config().Tunnels) == 0 {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if len(a.node.Config().Tunnels) != 0 {
		t.Fatal("timeout failed")
	}
	if _, err := RecoverConfigFile(b.cfgPath); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.LoadFile(b.cfgPath)
	if err != nil || len(loaded.Config.Tunnels) != 0 {
		t.Fatal("other end failed recovery")
	}
}
func TestSharedSimultaneousChange(t *testing.T) {
	a, _, o, p, _ := sharedFixtures(t)
	ctx := t.Context()
	r, status := a.srv.sharedRun(ctx, o, sharedMsg{Action: "preview", Spec: p}, freePort(t))
	if status != 200 {
		t.Fatal(status)
	}
	if a.srv.sharedStep(o, sharedMsg{Action: "prepare", Token: r.Token}).Code != "prepared" {
		t.Fatal("prepare")
	}
	data, _, _ := a.srv.readConfigFile()
	doc, _ := readTree(data)
	doc["tunnels"].([]map[string]any)[0]["name"] = "concurrent"
	changed, _ := encodeTree(doc)
	if err := writeFileAtomic(a.cfgPath, changed); err != nil {
		t.Fatal(err)
	}
	if a.srv.sharedStep(o, sharedMsg{Action: "abort", Token: r.Token}).Code != "conflict" {
		t.Fatal("overwriting concurrent edit")
	}
	now, _, _ := a.srv.readConfigFile()
	if !strings.Contains(string(now), "concurrent") {
		t.Fatal("lost edit")
	}
}
