package api

import (
	"net/http/httptest"
	"testing"
	"time"

	"marmot/internal/store"
)

func TestConsoleSupportedScopes(t *testing.T) {
	f := newFixture(t)
	c := f.login("root", ownerPassword)
	const grants = "/api/v1/console/grants"
	st := f.srv.cfg.Store
	for _, scope := range []string{"status", "traffic", "tunnels"} {
		var v struct{ Secret string }
		if code := c.do("POST", grants, grantForm{Name: scope, Scope: scope, TTL: 1}, &v); code != 200 {
			t.Fatal(scope, code)
		}
		req := httptest.NewRequest("GET", "https://localhost/api/v1/console/read/"+scope, nil)
		req.Header.Set("Authorization", "Bearer "+v.Secret)
		w := httptest.NewRecorder()
		f.srv.Handler().ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatal(scope, w.Code)
		}
	}
	if code := c.do("POST", grants, grantForm{Name: "removed", Scope: "vless", TTL: 1}, nil); code != 400 {
		t.Errorf("removed scope returned %d", code)
	}
	rows, err := st.Grants(t.Context())
	if err != nil || len(rows) != 3 {
		t.Fatal("list")
	}
	old := store.Grant{ID: "old", Name: "legacy", Owner: rows[0].Owner, Scope: "vless", Unit: "example", Host: "example.invalid", Expires: time.Now().Add(time.Hour).UnixMilli()}
	secret := "mm_" + randomToken(32)
	if err := st.AddGrant(t.Context(), old, tokenHash(secret)); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{"read/vless": 401, "read/status": 401, "subscribe/" + secret: 404} {
		req := httptest.NewRequest("GET", "https://localhost/api/v1/console/"+path, nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		w := httptest.NewRecorder()
		f.srv.Handler().ServeHTTP(w, req)
		if w.Code != want {
			t.Errorf("legacy response %d, want %d", w.Code, want)
		}
	}
	if c.do("GET", grants, nil, &rows) != 200 || len(rows) != 4 {
		t.Fatal("list with legacy")
	}
	if c.do("POST", grants+"/old/rotate", nil, nil) != 404 {
		t.Error("legacy rotation accepted")
	}
	if c.do("POST", grants+"/old/revoke", nil, nil) != 204 {
		t.Fatal("revoke")
	}
	if c.do("GET", grants, nil, &rows) != 200 || len(rows) != 3 {
		t.Fatal("list after revoke")
	}
}
