package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"marmot/internal/store"
)

func TestConsoleGrantLifecycle(t *testing.T) {
	f := newFixture(t)
	c := f.login("root", ownerPassword)
	const grants = "/api/v1/console/grants"
	var v struct{ Secret, ID string }
	form := grantForm{Name: "monitor", Scope: "status", TTL: 2, Days: 1}
	f.addAdmin("reader", ownerPassword, store.RoleViewer)
	reader := f.login("reader", ownerPassword)
	if code := reader.do("POST", grants, form, nil); code != 403 {
		t.Fatalf("viewer %d", code)
	}
	if code := c.do("POST", grants, form, &v); code != 200 || v.Secret == "" {
		t.Fatalf("create %d", code)
	}
	lookup := func(scope, secret string, want int) {
		req := httptest.NewRequest(http.MethodGet, "https://localhost/api/v1/console/read/"+scope, nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		w := httptest.NewRecorder()
		f.srv.Handler().ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("read %s: %d", scope, w.Code)
		}
	}
	lookup("status", v.Secret, 200)
	for _, forwarded := range []string{"", "https"} {
		req := httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/console/read/status", nil)
		req.Header.Set("Authorization", "Bearer "+v.Secret)
		req.Header.Set("X-Forwarded-Proto", forwarded)
		w := httptest.NewRecorder()
		f.srv.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("plain HTTP with forwarded protocol %q returned %d", forwarded, w.Code)
		}
	}
	lookup("traffic", v.Secret, 401)
	first := v.Secret
	if code := c.do("POST", grants+"/"+v.ID+"/rotate", nil, &v); code != 200 || first == v.Secret {
		t.Fatal("rotate")
	}
	lookup("status", first, 401)
	lookup("status", v.Secret, 200)
	for _, op := range []string{"disable", "enable", "revoke"} {
		if c.do("POST", grants+"/"+v.ID+"/"+op, nil, nil) != 204 {
			t.Fatal(op)
		}
		want := 401
		if op == "enable" {
			want = 200
		}
		lookup("status", v.Secret, want)
	}
}
func TestConsoleSessions(t *testing.T) {
	f := newFixture(t)
	a := f.login("root", ownerPassword)
	b := f.login("root", ownerPassword)
	const p = "/api/v1/console/sessions"
	var rows []store.ConsoleSession
	if a.do("GET", p, nil, &rows) != 200 || len(rows) != 2 {
		t.Fatal("sessions")
	}
	for _, v := range rows {
		if v.Current || strings.TrimSpace(v.ID) == "" {
			continue
		}
		if a.do("DELETE", p+"/"+v.ID, nil, nil) != 204 {
			t.Fatal("revoke")
		}
	}
	if b.do("GET", "/api/v1/auth/me", nil, nil) != 401 || a.do("GET", "/api/v1/auth/me", nil, nil) != 200 {
		t.Fatal("wrong session")
	}
}
