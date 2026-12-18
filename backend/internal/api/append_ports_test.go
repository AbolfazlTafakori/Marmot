package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"marmot/internal/config"
)

func TestAppendPorts(t *testing.T) {
	f := newFixture(t)
	cl := f.login("root", ownerPassword)
	p := setupR02Peer(t, f, cl)
	var created struct{ Version string }
	first := freePort(t)
	if code := cl.do("POST", "/api/v1/tunnels", map[string]any{"id": "batch", "mode": "relay", "members": []map[string]any{{"peerId": p, "role": "exit", "weight": 10}}, "services": []map[string]any{{"id": "old", "port": first, "kind": "port", "targetPort": 8080, "protocols": []string{"tcp"}}}}, &created); code != 201 {
		t.Fatal(code)
	}
	add := func(rev, body string, want int) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), "POST", f.ts.URL+"/api/v1/tunnels/batch/ports", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-CSRF-Token", cl.csrf)
		req.Header.Set("If-Match", rev)
		req.Header.Set("Content-Type", "application/json")
		res, err := cl.hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("got %d want %d", res.StatusCode, want)
		}
	}
	next := freeTCPUDPPort(t)
	body := fmt.Sprintf(`{"ports":[{"port":%d,"targetPort":8888,"protocol":"tcp"},{"port":%d,"targetPort":9999,"protocol":"udp"}]}`, next, next)
	add("", body, 428)
	add(created.Version, strings.Replace(body, "udp", "both", 1), 409)
	add(created.Version, strings.Replace(body, fmt.Sprint(next), "22", 1), 422)
	add(created.Version, body, 200)
	add(created.Version, body, 409)
	cfg, err := config.LoadFile(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	sv := cfg.Config.Tunnels[0].Services
	if len(sv) != 3 || sv[0].ID != "old" || sv[0].Port != first || sv[1].Bind != "127.0.0.1" || sv[2].TargetPort != 9999 {
		t.Fatal(sv)
	}
}
func TestAppendPortsPreservesPolicy(t *testing.T) {
	c := &config.Config{Tunnels: []config.Tunnel{{ID: "a", Services: []config.TunnelService{{ID: "port-9000-both", Kind: "split_dns", AllowedTargets: []string{"127.0.0.1:53"}, Quota: 75}}}}}
	for _, items := range [][]portAddition{nil, make([]portAddition, 129), {{1, 0, "tcp"}}, {{1, 1, "other"}}, {{9000, 1, "both"}, {9000, 1, "tcp"}}} {
		if appendPorts(c, "a", items) == nil || len(c.Tunnels[0].Services) != 1 {
			t.Fatal(items)
		}
	}
	if err := appendPorts(c, "a", []portAddition{{9000, 8080, "both"}}); err != nil {
		t.Fatal(err)
	}
	sv := c.Tunnels[0].Services
	if sv[1].ID == sv[0].ID || len(sv[1].Protocols) != 2 || sv[0].Quota != 75 || len(sv[0].AllowedTargets) != 1 {
		t.Fatal(sv)
	}
}
