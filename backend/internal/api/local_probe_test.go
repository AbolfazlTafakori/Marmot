package api

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"marmot/internal/config"
)

// The updater and the container health check ask /readyz from the server
// itself; a wrong 403 there rolls a healthy version back.
func TestReadyzAnswersTheServerItself(t *testing.T) {
	f := newFixture(t)
	get := func(path, from, to string) int {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = net.JoinHostPort(from, "5555")
		local := &net.TCPAddr{IP: net.ParseIP(to), Port: 443}
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.Addr(local)))
		w := httptest.NewRecorder()
		f.srv.handler.ServeHTTP(w, r)
		return w.Code
	}
	if _, _, err := f.srv.mutateConfig(func(c *config.Config) error { c.API.AllowIPs = []string{"203.0.113.0/24"}; return nil }); err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		t.Helper()
		for _, c := range []struct {
			path, from, to string
			want           int
		}{
			{"/readyz", "127.0.0.1", "127.0.0.1", 200},
			{"/readyz", "192.0.2.1", "192.0.2.1", 200}, // a panel bound to its public address
			{"/readyz", "198.51.100.9", "192.0.2.1", 403},
			{"/api/v1/auth/me", "127.0.0.1", "127.0.0.1", 403},
		} {
			if got := get(c.path, c.from, c.to); got != c.want {
				t.Errorf("%s: %s from %s: %d, want %d", when, c.path, c.from, got, c.want)
			}
		}
	}
	check("allow list")
	if err := os.WriteFile(f.cfgPath+".access-revert.review", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	check("access review")
}
