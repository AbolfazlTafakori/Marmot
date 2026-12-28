package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/store"
)

// request is one call with an optional revision, answered through the full
// handler chain and checked against the contract.
func (c *client) request(t *testing.T, method, path, revision, body string) (int, errorView) {
	t.Helper()
	req, err := http.NewRequest(method, c.f.ts.URL+"/api/v1"+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(csrfHeader, c.csrf)
	req.Header.Set("Content-Type", "application/json")
	if revision != "" {
		req.Header.Set("If-Match", revision)
	}
	res, err := c.hc.Do(req)
	if err != nil {
		t.Fatal(method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	var e errorView
	_ = json.NewDecoder(res.Body).Decode(&e)
	return res.StatusCode, e
}

func ownerAuth(t *testing.T, f *fixture) *authCtx {
	t.Helper()
	admin, err := f.store.AdminByUsername(t.Context(), "root")
	if err != nil {
		t.Fatal(err)
	}
	return &authCtx{admin: admin, session: &store.AuthSession{}, ip: "127.0.0.1"}
}

// A change that took place is recorded even if its author did not wait for
// the answer.
func TestActionsAreAuditedAfterTheClientLeft(t *testing.T) {
	f, c, body, _ := qaTunnel(t)
	qaRequest(t, c, "POST", "", body, "", 201)
	a := ownerAuth(t, f)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(gone)
	r.SetPathValue("tunnelId", "test-tun")
	f.srv.handleTunnelStop(httptest.NewRecorder(), r, a)
	if f.node.Tunnels()[0].Enabled {
		t.Fatal("not stopped")
	}
	if got := auditActions(t, f)[0]; got != "tunnel.stop" {
		t.Fatal("the stop is not in the audit log; newest entry:", got)
	}
}

func TestUnknownIdentifiers(t *testing.T) {
	f, c, body, _ := qaTunnel(t)
	qaRequest(t, c, "POST", "", body, "", 201)
	revision := qaRevision(t, f)
	for _, tc := range []struct {
		method, path, body, code string
		status                   int
	}{
		{"GET", "/peers/nobody", "", "not_found", 404},
		{"PUT", "/peers/nobody", `{"publicKey":"pending","endpoints":[]}`, "not_found", 404},
		{"DELETE", "/peers/nobody", "", "not_found", 404},
		{"DELETE", "/peers/Not_An_ID", "", "not_found", 404},
		{"GET", "/peers/nobody/paths", "", "not_found", 404},
		{"PUT", "/peers/nobody/memberships", `{"enabled":true,"tunnelIds":["test-tun"]}`, "not_found", 404},
		{"GET", "/peers/nobody/shared", "", "peer", 404},
		{"PUT", "/peers/nobody/shared", `{"enabled":false}`, "peer", 404},
		{"PUT", "/peers/nobody/trials", `{"enabled":true,"low":20000,"high":20010}`, "permission", 422},
		{"POST", "/peers/nobody/trials", `{"low":20000,"high":20010,"carriers":["tcp"],"direction":"forward"}`, "", 422},
		{"PUT", "/tunnels/nothing", `{"name":"x"}`, "not_found", 404},
		{"DELETE", "/tunnels/nothing", "", "not_found", 404},
		{"POST", "/tunnels/nothing/start", "", "not_found", 404},
		{"POST", "/tunnels/nothing/stop", "", "not_found", 404},
		{"POST", "/tunnels/nothing/clone", `{"newId":"copy"}`, "not_found", 404},
		{"POST", "/tunnels/nothing/ports", `{"ports":[{"port":20001,"targetPort":80,"protocol":"tcp"}]}`, "not_found", 404},
		{"GET", "/tunnels/nothing/restart", "", "not_found", 404},
		{"PUT", "/tunnels/nothing/restart", `{"hours":1,"confirm":true}`, "not_found", 404},
		{"GET", "/tunnels/nobody/link", "", "not_found", 404},
		{"DELETE", "/admins/nobody", "", "not_found", 404},
		{"DELETE", "/console/sessions/nothing", "", "not_found", 404},
		{"POST", "/console/grants/nothing/revoke", "", "not_found", 404},
		{"DELETE", "/fleet/nobody", "", "changed", 409},
		{"GET", "/config/sections/nothing", "", "not_found", 404},
		{"GET", "/system/units/marmot-tun@x/profile", "", "unknown_unit", 404},
		{"GET", "/system/units/marmot-tun@x/client-config", "", "unknown_unit", 404},
		{"POST", "/system/units", `{"name":"marmot-tun@x","action":"start","expected":"inactive"}`, "unknown_unit", 404},
		{"POST", "/config/rollback", `{"version":"0000000000000000"}`, "not_found", 404},
		{"GET", "/nothing", "", "not_found", 404},
	} {
		status, e := c.request(t, tc.method, tc.path, revision, tc.body)
		if status != tc.status || tc.code != "" && e.Code != tc.code {
			t.Errorf("%s %s: %d %q, want %d %q", tc.method, tc.path, status, e.Code, tc.status, tc.code)
		}
	}
	if qaRevision(t, f) != revision {
		t.Error("an unknown identifier changed the configuration")
	}
}

// revisionWrites are the changes that are made on a reviewed revision.
func revisionWrites(peer string, port uint16) []struct{ method, path, body string } {
	return []struct{ method, path, body string }{
		{"PUT", "/tunnels/test-tun", `{"name":"renamed"}`},
		{"PUT", "/peers/" + peer + "/memberships", `{"enabled":true,"tunnelIds":["test-tun"]}`},
		{"POST", "/tunnels/test-tun/ports", `{"ports":[{"port":` + itoa(port) + `,"targetPort":80,"protocol":"tcp"}]}`},
		{"POST", "/config/sections/telemetry", `{"values":{"log_level":"debug"}}`},
		{"PUT", "/config/sections/telemetry", `{"values":{"log_level":"warn"}}`},
		{"POST", "/tunnels/preview", `{"tunnelId":"test-tun","update":{"name":"x"}}`},
	}
}

func TestStaleRevisionIsRefused(t *testing.T) {
	f, c, body, peer := qaTunnel(t)
	qaRequest(t, c, "POST", "", body, "", 201)
	revision := qaRevision(t, f)
	writes := revisionWrites(peer.ID, freePort(t))
	writes = append(writes, []struct{ method, path, body string }{
		{"POST", "/tunnels", `{"id":"second","members":[],"services":[]}`},
		{"PUT", "/peers/" + peer.ID, `{"publicKey":"` + peer.PublicKey + `","endpoints":[]}`},
		{"POST", "/tunnels/wizard", `{"name":"far","topology":"reverse","preset":"allweather"}`},
		{"POST", "/config/rollback", `{"version":"` + revision + `"}`},
		{"PUT", "/config", `{"toml":"x","version":"stale"}`},
	}...)
	for _, w := range writes {
		status, e := c.request(t, w.method, w.path, "0123456789abcdef", w.body)
		if status != 409 || e.Code != "version_conflict" {
			t.Errorf("%s %s: %d %q", w.method, w.path, status, e.Code)
		}
	}
	// Those that require a revision refuse a request without one.
	for _, w := range revisionWrites(peer.ID, freePort(t))[1:] {
		if status, _ := c.request(t, w.method, w.path, "", w.body); status != 428 {
			t.Errorf("%s %s without If-Match: %d", w.method, w.path, status)
		}
	}
	if qaRevision(t, f) != revision {
		t.Error("a stale request changed the configuration")
	}
}

func TestConcurrentWritersOneWins(t *testing.T) {
	f, c, body, peer := qaTunnel(t)
	qaRequest(t, c, "POST", "", body, "", 201)
	for _, w := range []struct{ method, path, body string }{
		{"PUT", "/tunnels/test-tun", `{"name":"%s"}`},
		{"PUT", "/peers/" + peer.ID, `{"publicKey":"` + peer.PublicKey + `","weight":%s,"ipv4Pool":["127.0.0.1"],"endpoints":[]}`},
		{"PUT", "/config/sections/telemetry", `{"values":{"log_level":"%s"}}`},
	} {
		values := []string{"first", "second", "third", "fourth"}
		switch {
		case strings.Contains(w.path, "peers"):
			values = []string{"3", "4", "5", "6"}
		case strings.Contains(w.path, "telemetry"):
			values = []string{"debug", "warn", "error", "info"}
		}
		revision := qaRevision(t, f)
		results := make([]int, len(values))
		var wg sync.WaitGroup
		for i, v := range values {
			wg.Go(func() { results[i], _ = c.request(t, w.method, w.path, revision, strings.Replace(w.body, "%s", v, 1)) })
		}
		wg.Wait()
		won := 0
		for _, status := range results {
			switch status {
			case 200:
				won++
			case 409:
			default:
				t.Error(w.path, "status", status)
			}
		}
		if won != 1 {
			t.Errorf("%s: %d writers won on one revision: %v", w.path, won, results)
		}
	}
}

// With the database gone every handler answers, and none says why.
func TestStoreFailures(t *testing.T) {
	f, c, body, _ := qaTunnel(t)
	qaRequest(t, c, "POST", "", body, "", 201)
	a := ownerAuth(t, f)
	s := f.srv
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	if status, e := c.request(t, "GET", "/admins", "", ""); status != 500 || e.Code != "internal" {
		t.Error("session lookup:", status, e.Code)
	}
	if status, e := c.request(t, "POST", "/auth/login", "", `{"username":"root","password":"x"}`); status != 500 || e.Code != "internal" {
		t.Error("login:", status, e.Code)
	}
	for _, tc := range []struct {
		name, method, target, body string
		h                          handlerFunc
	}{
		{"admins", "GET", "/", "", s.handleAdminsList},
		{"admin create", "POST", "/", `{"username":"new-admin","password":"long-password-1","role":"viewer"}`, s.handleAdminCreate},
		{"admin delete", "DELETE", "/", "", s.handleAdminDelete},
		{"audit", "GET", "/", "", s.handleAudit},
		{"logout", "POST", "/", "", s.handleLogout},
		{"totp start", "POST", "/", "", s.handleTOTPStart},
		{"password", "PUT", "/", `{"currentPassword":"` + ownerPassword + `","newPassword":"another-password-1"}`, s.handlePasswordChange},
		{"traffic", "GET", "/?range=1h", "", s.handleTraffic},
		{"console history", "GET", "/?range=1h", "", s.consoleHistory},
		{"sessions", "GET", "/", "", s.consoleSessions},
		{"grants", "GET", "/", "", s.consoleGrants},
		{"fleet enroll", "POST", "/", `{"id":"remote-9","publicKey":"` + testPublicKey(t) + `"}`, s.enrollFleet},
		{"fleet forget", "DELETE", "/", "", s.forgetFleet},
	} {
		r := httptest.NewRequest(tc.method, tc.target, strings.NewReader(tc.body))
		r.Header.Set("If-Match", "key")
		w := httptest.NewRecorder()
		tc.h(w, r, a)
		var e errorView
		_ = json.Unmarshal(w.Body.Bytes(), &e)
		if w.Code != 500 || e.Code != "internal" || e.Message != "internal error" {
			t.Errorf("%s: %d %s", tc.name, w.Code, w.Body)
		}
	}
}

// A change that cannot be written must leave the node as it was and say so.
func TestUnwritableConfiguration(t *testing.T) {
	f, c, body, peer := qaTunnel(t)
	qaRequest(t, c, "POST", "", body, "", 201)
	if err := os.Mkdir(f.cfgPath+".pending", 0o700); err != nil {
		t.Fatal(err)
	}
	revision, running := qaRevision(t, f), f.node.Config()
	for _, w := range []struct{ method, path, body string }{
		{"PUT", "/tunnels/test-tun", `{"name":"renamed"}`},
		{"DELETE", "/tunnels/test-tun", ""},
		{"POST", "/tunnels/test-tun/clone", `{"newId":"copy","newPort":` + itoa(freePort(t)) + `}`},
		{"POST", "/tunnels/test-tun/ports", `{"ports":[{"port":` + itoa(freePort(t)) + `,"targetPort":80,"protocol":"tcp"}]}`},
		{"PUT", "/peers/" + peer.ID, `{"publicKey":"` + peer.PublicKey + `","weight":9,"ipv4Pool":["127.0.0.1"],"endpoints":[]}`},
		{"POST", "/peers", `{"id":"extra","publicKey":"` + testPublicKey(t) + `","endpoints":[]}`},
		{"PUT", "/config/sections/telemetry", `{"values":{"log_level":"debug"}}`},
		{"PUT", "/steering", `{"ports":[]}`},
		{"PUT", "/alerts", `{"webhookUrl":"http://127.0.0.1:1/h"}`},
		{"PUT", "/entry-failover", `{"records":[]}`},
	} {
		status, e := c.request(t, w.method, w.path, revision, w.body)
		if status != 500 || e.Code != "internal" {
			t.Errorf("%s %s: %d %q %s", w.method, w.path, status, e.Code, e.Message)
		}
		if qaRevision(t, f) != revision || f.node.Config() != running {
			t.Fatalf("%s %s: changed the node or the file", w.method, w.path)
		}
	}
}

func testPublicKey(t *testing.T) string {
	t.Helper()
	id, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return config.FormatPublicKey(id.PublicKey())
}
