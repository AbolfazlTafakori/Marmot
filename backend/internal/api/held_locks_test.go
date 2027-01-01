package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"marmot/internal/store"
)

// probeWriter stands for a client that reads slowly: whatever is locked while
// the reply is written stays locked for as long as it likes.
type probeWriter struct {
	*httptest.ResponseRecorder
	s    *Server
	held map[string]bool
}

func (p *probeWriter) Write(b []byte) (int, error) {
	for name, m := range map[string]interface {
		TryLock() bool
		Unlock()
	}{"cfgMu": &p.s.cfgMu, "restarts.mu": &p.s.restarts.mu, "certificates.mu": &p.s.certificates.mu,
		"certificates.work": &p.s.certificates.work, "updater.mu": &p.s.updater.mu} {
		if m.TryLock() {
			m.Unlock()
		} else {
			p.held[name] = true
		}
	}
	return p.ResponseRecorder.Write(b)
}

func TestRepliesAreWrittenWithoutLocks(t *testing.T) {
	f, c, body, _ := qaTunnel(t)
	qaRequest(t, c, "POST", "", body, "", 201)
	s := f.srv
	s.cfg.Restart = func() {}
	admin, err := f.store.AdminByUsername(t.Context(), "root")
	if err != nil {
		t.Fatal(err)
	}
	a := &authCtx{admin: admin, session: &store.AuthSession{}}
	for _, tc := range []struct {
		name, method, body string
		h                  handlerFunc
		status             int
	}{
		{"tunnel list", "GET", "", s.handleTunnelsList, 200},
		{"tunnel start", "POST", "", s.handleTunnelStart, 200},
		{"tunnel stop", "POST", "", s.handleTunnelStop, 200},
		{"schedule", "GET", "", s.restartTunnel, 200},
		{"restart preview", "POST", `{"confirm":false}`, s.serviceRestart, 200},
		{"reload", "POST", "", s.handleReload, 204},
		{"recovery", "GET", "", s.recoveryPanel, 200},
		{"certificates", "GET", "", s.certificatePanel, 200},
		{"certificate refusal", "POST", `{"action":"stage"}`, s.certificatePanel, 422},
		{"update refusal", "POST", `{"action":"check"}`, s.updatePanel, 409},
		{"access confirm", "PUT", `{"operation":"confirm"}`, s.localSection, 409},
	} {
		r := httptest.NewRequest(tc.method, "/", strings.NewReader(tc.body))
		r.SetPathValue("tunnelId", "test-tun")
		r.SetPathValue("section", "security")
		r.Header.Set("If-Match", "stale")
		w := &probeWriter{ResponseRecorder: httptest.NewRecorder(), s: s, held: map[string]bool{}}
		tc.h(w, r, a)
		if w.Code != tc.status {
			t.Errorf("%s: status %d, want %d: %s", tc.name, w.Code, tc.status, w.Body)
		}
		if len(w.held) != 0 {
			t.Errorf("%s: written while holding %v", tc.name, w.held)
		}
		if w.Code != http.StatusNoContent && (w.Body.Len() == 0 || w.Header().Get("Content-Type") == "") {
			t.Errorf("%s: empty reply", tc.name)
		}
	}
}
