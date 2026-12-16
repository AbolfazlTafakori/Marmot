package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecoyNginx(t *testing.T) {
	d1, err := NewDecoy(map[string]any{"decoy": "nginx", "decoy_seed": "node-a", "decoy_index": true})
	if err != nil {
		t.Fatal(err)
	}
	d2, err := NewDecoy(map[string]any{"decoy": "nginx", "decoy_seed": "node-b"})
	if err != nil {
		t.Fatal(err)
	}
	if d1.etag == d2.etag && d1.serverHeader == d2.serverHeader {
		t.Fatal("distinct seeds produced identical decoy identities")
	}
	// Default (decoy_index=false) returns nginx 404 on /.
	recDefault := httptest.NewRecorder()
	d2.ServeHTTP(recDefault, httptest.NewRequest(http.MethodGet, "/", nil))
	if recDefault.Code != http.StatusNotFound || !strings.HasPrefix(recDefault.Header().Get("Server"), "nginx") {
		t.Fatalf("default GET /: status=%d server=%q", recDefault.Code, recDefault.Header().Get("Server"))
	}

	// GET / -> 200 nginx welcome
	rec := httptest.NewRecorder()
	d1.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /: status=%d", rec.Code)
	}
	if !strings.HasPrefix(rec.Header().Get("Server"), "nginx") {
		t.Fatalf("unexpected Server header: %q", rec.Header().Get("Server"))
	}
	if !strings.Contains(rec.Body.String(), "Welcome to nginx!") {
		t.Fatal("missing nginx welcome body")
	}

	// HEAD / -> 200 with no body
	recHead := httptest.NewRecorder()
	d1.ServeHTTP(recHead, httptest.NewRequest(http.MethodHead, "/", nil))
	if recHead.Code != http.StatusOK || recHead.Body.Len() != 0 {
		t.Fatalf("HEAD /: status=%d len=%d", recHead.Code, recHead.Body.Len())
	}

	// GET /ws (non-upgrade probe) -> 404 nginx HTML
	rec404 := httptest.NewRecorder()
	d1.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/ws", nil))
	if rec404.Code != http.StatusNotFound || !strings.Contains(rec404.Body.String(), "404 Not Found") {
		t.Fatalf("GET /ws: status=%d body=%q", rec404.Code, rec404.Body.String())
	}
}

func TestDecoyNoneAndValidation(t *testing.T) {
	d, err := NewDecoy(map[string]any{"decoy": "none"})
	if err != nil || d != nil {
		t.Fatalf("decoy none: d=%v err=%v", d, err)
	}
	rec := httptest.NewRecorder()
	d.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("nil decoy status=%d", rec.Code)
	}
	if _, err := NewDecoy(map[string]any{"decoy": "apache"}); err == nil {
		t.Fatal("expected error for unknown decoy mode")
	}
}
