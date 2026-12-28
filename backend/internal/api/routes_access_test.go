package api

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/store"
)

// apiRoute is one registered pattern. min is the least role of a session
// route; a route that does not use the session cookie has no min and names
// the status of a bare request instead.
type apiRoute struct {
	method, path string
	min          store.Role
	public       int
}

// apiRoutes lists every pattern of routes.go and console_access.go, relative
// to /api/v1. A new endpoint is added here with its least role.
func apiRoutes() []apiRoute {
	const v, o, w = store.RoleViewer, store.RoleOperator, store.RoleOwner
	session := func(min store.Role, methods, path string) []apiRoute {
		var out []apiRoute
		for _, m := range strings.Fields(methods) {
			out = append(out, apiRoute{method: m, path: path, min: min})
		}
		return out
	}
	public := func(status int, method, path string) []apiRoute {
		return []apiRoute{{method: method, path: path, public: status}}
	}
	var all []apiRoute
	for _, group := range [][]apiRoute{
		public(200, "GET", "/healthz"), public(200, "GET", "/readyz"),
		public(400, "POST", "/auth/login"), // no body
		public(404, "GET", "/system/delegated/{name}"), public(404, "POST", "/system/delegated/{name}"), public(404, "PUT", "/system/delegated/{name}"),
		public(404, "GET", "/fleet/{nodeId}/challenge"), public(404, "POST", "/fleet/report"), // TLS only
		public(401, "GET", "/console/read/{scope}"), // bearer grant over TLS only

		session(v, "POST", "/auth/logout"), session(v, "GET", "/auth/me"), session(v, "PUT", "/auth/password"),
		session(v, "POST PUT DELETE", "/auth/totp"),
		session(w, "GET POST", "/system/profile-groups"),
		session(w, "GET POST PUT", "/system/units/{name}/profile"), session(w, "GET", "/system/units/{name}/client-config"),
		session(w, "GET POST", "/system/units"),
		session(w, "GET POST PUT", "/fleet/bootstrap"),
		session(v, "GET", "/fleet"), session(w, "POST", "/fleet"), session(w, "DELETE", "/fleet/{nodeId}"),
		session(v, "GET", "/node/status"), session(v, "GET", "/node/identity"),
		session(o, "POST", "/node/reload"), session(o, "POST", "/node/doctor"), session(o, "POST", "/node/speedtest"),
		session(o, "GET", "/alerts"), session(w, "PUT", "/alerts"), session(w, "POST", "/alerts/test"),
		session(o, "GET", "/entry-failover"), session(w, "PUT", "/entry-failover"),
		session(v, "GET", "/config/sections/{section}"), session(o, "POST PUT", "/config/sections/{section}"),
		session(v, "GET", "/config"), session(o, "PUT", "/config"), session(v, "POST", "/config/validate"),
		session(v, "GET", "/config/history"), session(o, "POST", "/config/rollback"),
		session(v, "GET", "/system/sysctl"), session(o, "POST", "/system/sysctl"),
		session(v, "GET", "/tunnels"), session(o, "POST", "/tunnels"),
		session(o, "POST", "/tunnels/{tunnelId}/ports"), session(o, "POST", "/tunnels/{tunnelId}/start"),
		session(o, "POST", "/tunnels/{tunnelId}/stop"), session(o, "POST", "/tunnels/{tunnelId}/clone"),
		session(o, "PUT DELETE", "/tunnels/{tunnelId}"),
		session(o, "GET", "/tunnels/capabilities"), session(o, "POST", "/tunnels/preview"),
		session(o, "POST", "/tunnels/wizard"), session(o, "POST", "/tunnels/join"), session(o, "GET", "/tunnels/{peerId}/link"),
		session(v, "GET", "/steering"), session(o, "PUT", "/steering"),
		session(v, "GET", "/peers"), session(o, "POST", "/peers"),
		session(v, "GET", "/peers/{peerId}"), session(o, "PUT DELETE", "/peers/{peerId}"),
		session(o, "PUT", "/peers/{peerId}/memberships"), session(v, "GET", "/peers/{peerId}/paths"),
		session(v, "GET", "/stats/traffic"),
		session(w, "GET POST", "/admins"), session(w, "DELETE", "/admins/{adminId}"),
		session(o, "GET", "/audit"), session(o, "GET", "/logs"), session(o, "GET", "/logs/live"),
		session(w, "GET POST", "/node/restart"),
		session(v, "GET", "/tunnels/{tunnelId}/restart"), session(o, "POST PUT", "/tunnels/{tunnelId}/restart"),
		session(o, "GET", "/alerts/rules"), session(w, "PUT", "/alerts/rules"),
		session(o, "GET POST DELETE", "/peers/{peerId}/trials"), session(w, "PUT", "/peers/{peerId}/trials"),
		session(w, "GET POST", "/node/update"), session(w, "GET POST", "/node/certificates"),
		session(v, "GET", "/recovery"), session(w, "POST", "/recovery"),
		session(o, "GET POST", "/peers/{peerId}/shared"), session(w, "PUT", "/peers/{peerId}/shared"),
		session(v, "GET", "/ws"),
		session(v, "GET", "/console/resources"), session(v, "GET", "/console/history"),
		session(v, "GET", "/console/sessions"), session(v, "DELETE", "/console/sessions/{id}"),
		session(w, "GET POST", "/console/grants"), session(w, "POST", "/console/grants/{id}/{action}"),
	} {
		all = append(all, group...)
	}
	return all
}

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// contractRoutes reads "METHOD /path" of every operation in openapi.yaml.
func contractRoutes(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	inPaths, path := false, ""
	for line := range strings.SplitSeq(strings.ReplaceAll(string(raw), "\r", ""), "\n") {
		switch {
		case line == "paths:":
			inPaths = true
		case line != "" && line[0] != ' ' && line[0] != '#':
			inPaths = false
		case inPaths && strings.HasPrefix(line, "  /"):
			path = strings.TrimSuffix(strings.TrimSpace(line), ":")
		case inPaths && strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     "):
			method, _, _ := strings.Cut(strings.TrimSpace(line), ":")
			switch method {
			case "get", "put", "post", "delete", "patch", "head":
				out = append(out, strings.ToUpper(method)+" "+pathParam.ReplaceAllString(path, "{}"))
			}
		}
	}
	return out
}

func TestEveryContractRouteIsInTheAccessTable(t *testing.T) {
	table := map[string]bool{}
	for _, r := range apiRoutes() {
		key := r.method + " " + pathParam.ReplaceAllString(r.path, "{}")
		if table[key] {
			t.Error("listed twice:", key)
		}
		table[key] = true
	}
	contract := contractRoutes(t)
	if len(contract) < 100 {
		t.Fatal("openapi.yaml was not understood, operations:", len(contract))
	}
	for _, op := range contract {
		if !table[op] {
			t.Error("openapi.yaml operation without an access test:", op)
		}
		delete(table, op)
	}
	// Server to server only, so not part of the panel's contract.
	for _, op := range []string{"GET", "POST", "PUT"} {
		delete(table, op+" /system/delegated/{}")
	}
	for op := range table {
		t.Error("route missing from openapi.yaml:", op)
	}
}

// accessFixture has a real tunnel, peer, administrator and grant behind the
// path parameters, so that a request that got through would change something.
func accessFixture(t *testing.T) (*fixture, func(string) string) {
	t.Helper()
	f, c, body, peer := qaTunnel(t)
	qaRequest(t, c, "POST", "", body, "", 201)
	victim := f.addAdmin("victim", ownerPassword, store.RoleOperator)
	var grant struct{ ID string }
	if code := c.do("POST", "/api/v1/console/grants", grantForm{Name: "g", Scope: "status", TTL: 1}, &grant); code != 200 {
		t.Fatal("grant", code)
	}
	other := f.login("root", ownerPassword)
	var sessions []store.ConsoleSession
	if code := other.do("GET", "/api/v1/console/sessions", nil, &sessions); code != 200 {
		t.Fatal("sessions", code)
	}
	ref := ""
	for _, s := range sessions {
		if !s.Current {
			ref = s.ID
		}
	}
	fill := func(path string) string {
		if strings.HasPrefix(path, "/console/sessions/") {
			path = strings.Replace(path, "{id}", ref, 1)
		}
		return "/api/v1" + strings.NewReplacer("{tunnelId}", "test-tun", "{peerId}", peer.ID, "{adminId}", victim.ID,
			"{id}", grant.ID, "{action}", "revoke", "{nodeId}", "node-x", "{name}", "marmot-tun@x",
			"{section}", "telemetry", "{scope}", "status").Replace(path)
	}
	return f, fill
}

// send makes a request with the client's cookie and the given CSRF header.
// An optional body is sent with the current configuration revision.
func (c *client) send(t *testing.T, method, path, csrf string, body ...string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, c.f.ts.URL+path, strings.NewReader(strings.Join(body, "")))
	if err != nil {
		t.Fatal(err)
	}
	if len(body) > 0 {
		req.Header.Set("If-Match", qaRevision(t, c.f))
	}
	if csrf != "" {
		req.Header.Set(csrfHeader, csrf)
	}
	res, err := c.hc.Do(req)
	if err != nil {
		t.Fatal(method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	var e errorView
	if res.StatusCode >= 400 {
		data, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		_ = json.Unmarshal(data, &e)
	}
	return res.StatusCode, e.Code
}

func TestEveryRouteNeedsSessionRoleAndCSRF(t *testing.T) {
	f, fill := accessFixture(t)
	f.addAdmin("viewer", ownerPassword, store.RoleViewer)
	f.addAdmin("operator", ownerPassword, store.RoleOperator)
	anon, owner := f.anon(), f.login("root", ownerPassword)
	viewer, operator := f.login("viewer", ownerPassword), f.login("operator", ownerPassword)
	for _, r := range apiRoutes() {
		path := fill(r.path)
		name := r.method + " " + r.path
		if r.public != 0 {
			if got, _ := anon.send(t, r.method, path, ""); got != r.public {
				t.Errorf("%s: bare request got %d, want %d", name, got, r.public)
			}
			continue
		}
		if got, code := anon.send(t, r.method, path, ""); got != 401 || code != "unauthorized" {
			t.Errorf("%s: without a session got %d %q", name, got, code)
		}
		if r.method != "GET" {
			for _, csrf := range []string{"", "wrong", viewer.csrf} {
				if got, code := owner.send(t, r.method, path, csrf); got != 403 || code != "csrf" {
					t.Errorf("%s: CSRF token %q got %d %q", name, csrf, got, code)
				}
			}
		}
		var below []*client
		switch r.min {
		case store.RoleOperator:
			below = []*client{viewer}
		case store.RoleOwner:
			below = []*client{viewer, operator}
		}
		for _, c := range below {
			if got, code := c.send(t, r.method, path, c.csrf); got != 403 || code != "forbidden" {
				t.Errorf("%s: a role below %s got %d %q", name, r.min, got, code)
			}
		}
	}
}

// changingBodies is what a change would carry on the paths where one handler
// serves both reading and writing and tells them apart by the method.
var changingBodies = map[string]string{
	"/config/sections/{section}":  `{"values":{"log_level":"debug"}}`,
	"/tunnels/{tunnelId}/restart": `{"confirm":true,"hours":1}`,
	"/node/restart":               `{"confirm":true}`,
	"/alerts/rules":               `{"restart":true}`,
	"/peers/{peerId}/shared":      `{"enabled":true,"id":"x","low":2000,"high":3000,"target":2500}`,
	"/peers/{peerId}/trials":      `{"enabled":true,"low":20000,"high":20010}`,
	"/recovery":                   `{"file":"alerts"}`,
	"/console/grants":             `{"name":"head","scope":"status","ttl":1}`,
}

// nodeState is everything a request could change. The configuration history
// is left out: reading it records the current revision, by design.
func nodeState(t *testing.T, f *fixture) string {
	t.Helper()
	ctx := t.Context()
	state := map[string]any{}
	err := filepath.WalkDir(f.dir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && d.Name() == "history":
			return filepath.SkipDir
		case d.IsDir() || strings.HasPrefix(d.Name(), store.FileName):
			return nil
		}
		data, err := os.ReadFile(path)
		state[path] = sha256.Sum256(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	must := func(key string, v any, err error) {
		if err != nil {
			t.Fatal(key, err)
		}
		state[key] = v
	}
	admins, err := f.store.ListAdmins(ctx)
	must("admins", admins, err)
	for _, a := range admins {
		sessions, err := f.store.ConsoleSessions(ctx, a.ID, nil, "")
		must("sessions "+a.Username, sessions, err)
	}
	audit, _, err := f.store.ListAudit(ctx, 0, 200)
	must("audit", audit, err)
	grants, err := f.store.Grants(ctx)
	must("grants", grants, err)
	keys, err := f.store.FleetKeys(ctx)
	must("fleet", keys, err)
	for _, tun := range f.node.Tunnels() {
		state["tunnel "+tun.ID] = []any{tun.Enabled, tun.Generation}
	}
	f.srv.restarts.mu.Lock()
	defer f.srv.restarts.mu.Unlock()
	state["restarts"] = f.srv.restarts.jobs
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestHeadNeverMutatesOnAnyRoute(t *testing.T) {
	f, fill := accessFixture(t)
	owner := f.login("root", ownerPassword)
	// Without a supervisor a restart would be refused whatever the method.
	var restarts atomic.Int32
	f.srv.cfg.Restart = func() { restarts.Add(1) }
	before := nodeState(t, f)
	for _, r := range apiRoutes() {
		if r.path == "/ws" || r.path == "/logs/live" {
			continue // an upgrade is GET only; checked below
		}
		body := changingBodies[r.path]
		owner.send(t, "HEAD", fill(r.path), "", body)
		owner.send(t, "HEAD", fill(r.path), owner.csrf, body)
		if after := nodeState(t, f); after != before {
			t.Errorf("HEAD %s changed the node", r.path)
			before = after
		}
	}
	for _, path := range []string{"/ws", "/logs/live"} {
		if got, _ := owner.send(t, "HEAD", fill(path), ""); got < 400 {
			t.Error("HEAD upgraded", path, got)
		}
	}
	if nodeState(t, f) != before {
		t.Error("HEAD on a stream changed the node")
	}
	f.srv.cfgMu.Lock()
	busy := f.srv.restarts.busy
	f.srv.cfgMu.Unlock()
	if busy {
		t.Error("HEAD left a restart pending")
	}
	time.Sleep(time.Second) // a confirmed restart calls after half a second
	if n := restarts.Load(); n != 0 {
		t.Error("HEAD restarted the service", n, "times")
	}
}
