package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/node"
	"marmot/internal/store"
)

const fixtureMask = "aabbccddeeff001122334455"

func qaPeer(t *testing.T, c *client) peerView {
	t.Helper()
	id, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	p := peerView{ID: "test-peer", Weight: 2, PublicKey: config.FormatPublicKey(id.PublicKey()), IPv4Pool: []string{"127.0.0.1"}, Endpoints: []endpointView{{Transport: "udp", Ports: []int{int(freePort(t))}, Direction: "outbound", Options: map[string]any{"mask": fixtureMask, "pad_max": 32}}}}
	if code := c.do("POST", "/api/v1/peers", p, nil); code != 201 {
		t.Fatalf("seed peer %d", code)
	}
	return p
}
func TestConsoleConfigRoles(t *testing.T) {
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	qaPeer(t, owner)
	for _, role := range []store.Role{store.RoleViewer, store.RoleOperator, store.RoleOwner} {
		t.Run(string(role), func(t *testing.T) {
			f.addAdmin("qa-"+string(role), ownerPassword, role)
			c := f.login("qa-"+string(role), ownerPassword)
			for _, route := range []string{"/config", "/peers", "/peers/test-peer"} {
				var raw json.RawMessage
				if code := c.do("GET", "/api/v1"+route, nil, &raw); code != 200 {
					t.Fatal(code)
				}
				if strings.Contains(string(raw), fixtureMask) != (role != store.RoleViewer) {
					t.Errorf("mask visibility at %s", route)
				}
				if route == "/config" {
					var d struct{ Redacted bool }
					if json.Unmarshal(raw, &d) != nil || d.Redacted != (role == store.RoleViewer) {
						t.Error("wrong redaction flag")
					}
				}
			}
			code := c.do("GET", "/api/v1/tunnels/test-peer/link", nil, nil)
			if role == store.RoleViewer && code != 403 || role != store.RoleViewer && code != 200 {
				t.Errorf("link status %d", code)
			}
		})
	}
}
func TestViewerFailsClosed(t *testing.T) {
	f := newFixture(t)
	f.addAdmin("qa-reader", ownerPassword, store.RoleViewer)
	c := f.login("qa-reader", ownerPassword)
	if err := os.WriteFile(f.cfgPath, []byte("["+fixtureMask), 0600); err != nil {
		t.Fatal(err)
	}
	var raw json.RawMessage
	if code := c.do("GET", "/api/v1/config", nil, &raw); code != 500 || strings.Contains(string(raw), fixtureMask) {
		t.Errorf("unsafe failure: %d", code)
	}
}
func qaTunnel(t *testing.T) (*fixture, *client, map[string]any, peerView) {
	t.Helper()
	f := newFixture(t)
	c := f.login("root", ownerPassword)
	peer := qaPeer(t, c)
	port := freePort(t)
	req := map[string]any{"id": "test-tun", "name": "Fixture", "mode": "relay", "profile": "stable", "members": []map[string]any{{"peerId": peer.ID, "role": "exit", "weight": 2}}, "services": []map[string]any{{"id": "svc", "kind": "port", "bind": "127.0.0.1", "port": port, "targetPort": 443, "protocols": []string{"tcp"}, "class": "tunneled"}}}
	return f, c, req, peer
}
func qaRequest(t *testing.T, c *client, method, path string, body any, rev string, want int) validationResult {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(method, c.f.ts.URL+"/api/v1/tunnels"+path, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("If-Match", rev)
	req.Header.Set(csrfHeader, c.csrf)
	req.Header.Set("Content-Type", "application/json")
	r, err := c.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != want {
		t.Fatalf("%s %s got %d want %d", method, path, r.StatusCode, want)
	}
	var result validationResult
	if path == "/preview" && want == 200 {
		if err := json.NewDecoder(r.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
	}
	return result
}
func qaRevision(t *testing.T, f *fixture) string {
	t.Helper()
	_, v, e := f.srv.readConfigFile()
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func TestPreviewNoWrites(t *testing.T) {
	f, c, body, p := qaTunnel(t)
	rev := qaRevision(t, f)
	svc := body["services"].([]map[string]any)[0]
	for kind, protos := range map[string][]string{"port": {"tcp", "udp"}, "mixed": {"tcp", "udp"}, "http_connect": {"tcp"}, "split_dns": {"udp"}, "socks5": {"tcp", "udp"}} {
		svc["kind"] = kind
		svc["protocols"] = protos
		delete(svc, "targetPort")
		if kind == "port" {
			svc["targetPort"] = 443
		}
		res := qaRequest(t, c, "POST", "/preview", map[string]any{"create": body, "peer": p}, rev, 200)
		if !res.Valid {
			t.Errorf("%s: %v", kind, res.Issues)
		}
	}
	p.PublicKey = "bad"
	for _, invalid := range []any{map[string]any{"create": body, "peer": p}, map[string]any{"tunnelId": "missing", "update": map[string]any{"quotaBytes": -1}}, map[string]any{"wizard": map[string]any{"name": "bad_id"}}} {
		if qaRequest(t, c, "POST", "/preview", invalid, rev, 200).Valid {
			t.Error("invalid change accepted")
		}
	}
	qaRequest(t, c, "POST", "/preview", map[string]any{"create": body}, "stale", 409)
	if qaRevision(t, f) != rev || len(f.node.Tunnels()) != 0 {
		t.Fatal("preview mutated node")
	}
}
func TestStopRestartAndStructuralReload(t *testing.T) {
	for _, scenario := range []string{"restart", "reload"} {
		t.Run(scenario, func(t *testing.T) {
			f, c, body, _ := qaTunnel(t)
			qaRequest(t, c, "POST", "", body, "", 201)
			change := func(enabled bool) {
				qaRequest(t, c, "PUT", "/test-tun", map[string]any{"enabled": enabled}, qaRevision(t, f), 200)
			}
			change(false)
			if scenario == "reload" {
				qaRequest(t, c, "PUT", "/test-tun", map[string]any{"profile": "bulk"}, qaRevision(t, f), 200)
				if f.node.Tunnels()[0].Enabled {
					t.Fatal("re-enabled on edit")
				}
				change(true)
				if !f.node.Tunnels()[0].Enabled {
					t.Fatal("start failed")
				}
				qaRequest(t, c, "POST", "/test-tun/stop", nil, "", 200)
				loaded, err := config.LoadFile(f.cfgPath)
				if err != nil {
					t.Fatal(err)
				}
				if e := loaded.Config.Tunnels[0].Enabled; e != nil && !*e {
					t.Fatal("runtime stop persisted")
				}
				qaRequest(t, c, "PUT", "/test-tun", map[string]any{"enabled": false}, "stale", 409)
				qaRequest(t, c, "PUT", "/test-tun", map[string]any{"enabled": false}, "", 428)
				return
			}
			loaded, err := config.LoadFile(f.cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			id, err := crypto.LoadIdentity(filepath.Join(f.dir, "identity.key"))
			if err != nil {
				t.Fatal(err)
			}
			if err = f.node.Stop(); err != nil {
				t.Fatal(err)
			}
			f.node, err = node.New(loaded.Config, id, node.Options{Version: "test"})
			if err != nil {
				t.Fatal(err)
			}
			if err = f.node.Start(); err != nil {
				t.Fatal(err)
			}
			if f.node.Tunnels()[0].Enabled {
				t.Fatal("re-enabled on restart")
			}
		})
	}
}
func TestViewerPublicIdentityOnly(t *testing.T) {
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	var doc configDocument
	if owner.do("GET", "/api/v1/config", nil, &doc) != 200 {
		t.Fatal("read")
	}
	doc.TOML = strings.Replace(doc.TOML, "transport = \"tls\"", "transport = \"tcp\"", 1)
	doc.TOML = strings.Replace(doc.TOML, "sni = \"cdn.example.com\"", "mask = \""+fixtureMask+"\"", 1)
	if owner.do("PUT", "/api/v1/config", doc, nil) != 200 {
		t.Fatal("fixture mask")
	}
	var id identityView
	if owner.do("GET", "/api/v1/node/identity", nil, &id) != 200 {
		t.Fatal("owner identity")
	}
	p, err := parseJoinToken(id.JoinToken, 1)
	if err != nil || p.Endpoints[0].Options["mask"] != fixtureMask {
		t.Fatal("owner mask missing")
	}
	f.addAdmin("qa-reader", ownerPassword, store.RoleViewer)
	c := f.login("qa-reader", ownerPassword)
	var view identityView
	if c.do("GET", "/api/v1/node/identity", nil, &view) != 200 || view.PublicKey != id.PublicKey || view.JoinToken != "" {
		t.Fatal("viewer can export signed endpoint token")
	}
}

func TestPairingReplayMemoryOnly(t *testing.T) {
	var logs syncBuf
	f := newNamedFixture(t, "entry-01", &logs)
	c := f.login("root", ownerPassword)
	body, err := json.Marshal(map[string]any{"name": "new-exit", "topology": "reverse", "preset": "allweather", "publicHost": "127.0.0.1", "ports": []map[string]any{{"port": f.userPrt, "targetPort": f.userPrt}}})
	if err != nil {
		t.Fatal(err)
	}
	var first string
	rev := qaRevision(t, f)
	for i, header := range []string{"X-Idempotency-Key", "Idempotency-Key"} {
		req, err := http.NewRequest("POST", f.ts.URL+"/api/v1/tunnels/wizard", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(header, "qa-replay")
		req.Header.Set("If-Match", rev)
		req.Header.Set(csrfHeader, c.csrf)
		req.Header.Set("Content-Type", "application/json")
		r, err := c.hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var result tunnelWizardResponse
		err = json.NewDecoder(r.Body).Decode(&result)
		r.Body.Close()
		if err != nil || r.StatusCode != 201 || result.URI == "" {
			t.Fatalf("wizard status %d", r.StatusCode)
		}
		if i == 0 {
			first = result.URI
		} else if result.URI != first || r.Header.Get("X-Idempotency-Replayed") != "true" {
			t.Fatal("not safely replayed")
		}
	}
	if _, err := os.Stat(filepath.Join(f.dir, ".marmot-idempotency.json")); !os.IsNotExist(err) {
		t.Fatal("pairing cache written to disk")
	}
}
