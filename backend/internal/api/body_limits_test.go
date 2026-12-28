package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"marmot/internal/provision"
	"marmot/internal/serviceprofile"
)

// bodyRoute is a request whose handler reads a body of at most limit bytes and
// answers invalid JSON with bad.
type bodyRoute struct {
	method, path string
	limit, bad   int
}

func bodyRoutes() []bodyRoute {
	const unit = 2 * serviceprofile.Limit
	r := func(method, path string, limit, bad int) bodyRoute { return bodyRoute{method, path, limit, bad} }
	std := func(method, path string) bodyRoute { return r(method, path, maxBodyBytes, 400) }
	return []bodyRoute{
		std("POST", "/auth/login"), std("PUT", "/auth/password"), std("PUT", "/auth/totp"),
		std("POST", "/admins"), std("PUT", "/alerts"), std("PUT", "/alerts/rules"), std("PUT", "/entry-failover"),
		std("PUT", "/config"), std("POST", "/config/validate"), std("POST", "/config/rollback"),
		std("PUT", "/config/sections/{section}"), std("POST", "/config/sections/{section}"),
		std("POST", "/console/grants"), std("POST", "/fleet"),
		std("POST", "/node/doctor"), std("POST", "/node/speedtest"), std("POST", "/node/restart"),
		std("POST", "/peers"), std("PUT", "/peers/{peerId}"), std("PUT", "/peers/{peerId}/memberships"),
		std("PUT", "/peers/{peerId}/trials"), std("POST", "/peers/{peerId}/trials"),
		std("PUT", "/steering"), std("POST", "/system/units"),
		std("POST", "/tunnels"), std("PUT", "/tunnels/{tunnelId}"), std("POST", "/tunnels/{tunnelId}/clone"),
		std("POST", "/tunnels/{tunnelId}/ports"), std("PUT", "/tunnels/{tunnelId}/restart"), std("POST", "/tunnels/{tunnelId}/restart"),
		std("POST", "/tunnels/preview"), std("POST", "/tunnels/wizard"), std("POST", "/tunnels/join"),
		r("POST", "/recovery", 1024, 422),
		r("POST", "/node/update", 8192, 422), r("POST", "/node/certificates", 8192, 422),
		r("PUT", "/peers/{peerId}/shared", 8192, 422), r("POST", "/peers/{peerId}/shared", 8192, 422),
		r("PUT", "/fleet/bootstrap", 64<<10, 400), r("POST", "/fleet/bootstrap", 64<<10, 400),
		r("POST", "/fleet/report", 4096, 400),
		r("POST", "/system/profile-groups", 1<<20, 400),
		r("PUT", "/system/units/{name}/profile", unit, 400), r("POST", "/system/units/{name}/profile", unit, 400),
	}
}

// tlsOwner sends bodies as the owner over TLS, which some routes require.
type tlsOwner struct {
	f        *fixture
	fill     func(string) string
	cookies  []*http.Cookie
	csrf     string
	revision func() string
}

func newTLSOwner(t *testing.T) *tlsOwner {
	t.Helper()
	const unit = "marmot-tun@x"
	t.Setenv("MARMOT_MANAGED_UNITS", unit)
	f, fill := accessFixture(t)
	f.srv.units.dir = t.TempDir()
	f.srv.cfg.Restart = func() {}
	f.srv.bootstrap.inventory = &provision.Inventory{}
	c := f.login("root", ownerPassword)
	u, err := url.Parse(f.ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &tlsOwner{f: f, fill: fill, cookies: c.hc.Jar.Cookies(u), csrf: c.csrf, revision: func() string { return qaRevision(t, f) }}
}

func (o *tlsOwner) send(t *testing.T, method, path string, body io.Reader) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(method, "https://panel.example"+o.fill(path), body)
	for _, c := range o.cookies {
		req.AddCookie(c)
	}
	req.Header.Set(csrfHeader, o.csrf)
	req.Header.Set("If-Match", o.revision())
	w := httptest.NewRecorder()
	o.f.srv.Handler().ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}

func TestBodiesAreBoundedAndSingleValued(t *testing.T) {
	o := newTLSOwner(t)
	// Refused attempts on the shared tunnel are audited; nothing else moves.
	state := func() string {
		var m map[string]any
		if err := json.Unmarshal([]byte(nodeState(t, o.f)), &m); err != nil {
			t.Fatal(err)
		}
		delete(m, "audit")
		raw, _ := json.Marshal(m)
		return string(raw)
	}
	before, revision := state(), o.revision()
	for _, r := range bodyRoutes() {
		name := r.method + " " + r.path
		expect := func(what, body string, status int, code string) {
			t.Helper()
			got, raw := o.send(t, r.method, r.path, strings.NewReader(body))
			var e errorView
			_ = json.Unmarshal(raw, &e)
			if got != status || code != "" && e.Code != code {
				t.Errorf("%s, %s: got %d %q, want %d %q", name, what, got, e.Code, status, code)
			}
		}
		// Whitespace is part of the body: a valid value padded past the limit.
		expect("too large", "{}"+strings.Repeat(" ", r.limit), 413, "payload_too_large")
		expect("junk past the limit", "{}"+strings.Repeat(" ", r.limit)+"x", 413, "payload_too_large")
		expect("trailing value", "{} {}", r.bad, "")
		expect("invalid JSON", "{", r.bad, "")
	}
	if o.revision() != revision || state() != before {
		t.Error("a refused body changed the node")
	}
}
