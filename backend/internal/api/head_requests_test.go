package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"marmot/internal/config"
	"marmot/internal/store"
)

// headWithBody sends what a mutating request would carry, as HEAD and
// without the CSRF header.
func headWithBody(t *testing.T, c *client, path, rev string, body any) int {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("HEAD", c.f.ts.URL+path, bytes.NewReader(b))
	if rev != "" {
		req.Header.Set("If-Match", rev)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// The mux sends HEAD to the GET route, which asks only for the reading role.
func TestHeadNeverMutates(t *testing.T) {
	a, _, o, p, _ := sharedFixtures(t)
	r, status := a.srv.sharedRun(t.Context(), o, sharedMsg{Action: "preview", Spec: p})
	if status != 200 {
		t.Fatal(r)
	}
	if r, status = a.srv.sharedRun(t.Context(), o, sharedMsg{Action: "apply", Token: r.Token}); status != 200 {
		t.Fatal(r)
	}
	a.addAdmin("reader", ownerPassword, store.RoleViewer)
	v := a.login("reader", ownerPassword)
	raw, _ := os.ReadFile(a.cfgPath)
	rev := config.Version(raw)
	code := headWithBody(t, v, "/api/v1/config/sections/listeners", rev, map[string]any{"operation": "create", "transport": "tcp", "port": freePort(t)})
	if code != http.StatusOK {
		t.Errorf("HEAD of a readable section: %d", code)
	}
	headWithBody(t, v, "/api/v1/config/sections/telemetry", rev, map[string]any{"values": map[string]any{"log_level": "debug"}})
	if after, _ := os.ReadFile(a.cfgPath); !bytes.Equal(raw, after) {
		t.Error("a viewer changed the configuration with HEAD")
	}
	headWithBody(t, v, "/api/v1/tunnels/"+p.ID+"/restart", "", map[string]any{"confirm": true})
	a.srv.restarts.mu.Lock()
	defer a.srv.restarts.mu.Unlock()
	if j := a.srv.restarts.jobs[p.ID]; j.Result != "" {
		t.Error("a viewer restarted a tunnel with HEAD")
	}
}
