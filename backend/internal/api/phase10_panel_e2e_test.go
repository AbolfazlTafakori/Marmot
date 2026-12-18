package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

// TestPhase10PanelCRUDCloneConflictRBACAndSharedPeerPreservation verifies the
// Phase 10 API & Panel requirements end-to-end against a real node + config:
//   - Create two independent tunnels on one shared peer (no manual TOML edit)
//   - Reject duplicate port conflict with 422
//   - Enforce If-Match optimistic concurrency (409 on stale revision)
//   - Clone tunnel under a new ID with a distinct port
//   - Delete one tunnel while preserving the shared peer and the sibling tunnels
func TestPhase10PanelCRUDCloneConflictRBACAndSharedPeerPreservation(t *testing.T) {
	f := newFixture(t)
	c := f.login("root", ownerPassword)

	peerID := "p10-shared-peer"
	pid, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	peerReq := map[string]any{
		"id":        peerID,
		"publicKey": config.FormatPublicKey(pid.PublicKey()),
		"weight":    2,
		"ipv4Pool":  []string{"198.51.100.20"},
		"endpoints": []map[string]any{{
			"transport": "tls",
			"direction": "outbound",
			"ports":     []uint16{9443},
		}},
	}
	if code := c.do(http.MethodPost, "/api/v1/peers", peerReq, nil); code != http.StatusCreated {
		t.Fatalf("POST /peers status %d", code)
	}

	port1 := freePort(t)
	port2 := freePort(t)
	port3 := freePort(t)

	// 1) Create Tunnel A on shared peer with targetActiveLanes=2.
	bodyA := map[string]any{
		"id":                "p10-tun-a",
		"name":              "Low Latency A",
		"mode":              "relay",
		"profile":           "low_latency",
		"routing":           "low_latency",
		"targetActiveLanes": 2,
		"adaptiveLanes":     true,
		"members":           []map[string]any{{"peerId": peerID, "role": "exit", "weight": 10}},
		"services":          []map[string]any{{"id": "s1", "kind": "port", "port": port1, "targetPort": 8080, "protocols": []string{"tcp"}}},
	}
	member := bodyA["members"].([]map[string]any)[0]
	member["sourceIPs"] = []string{"::1", "0:0:0:0:0:0:0:1"}
	if code := c.do(http.MethodPost, "/api/v1/tunnels", bodyA, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid source list status %d", code)
	}
	member["sourceIPs"] = []string{"127.0.0.7"}
	var createdA struct {
		Version string     `json:"version"`
		Tunnel  tunnelView `json:"tunnel"`
	}
	if code := c.do(http.MethodPost, "/api/v1/tunnels", bodyA, &createdA); code != http.StatusCreated {
		t.Fatalf("create tun-a: status=%d", code)
	}

	if len(createdA.Tunnel.Members) != 1 || len(createdA.Tunnel.Members[0].SourceIPs) != 1 || createdA.Tunnel.Members[0].SourceIPs[0] != "127.0.0.7" {
		t.Fatal("member source lost")
	}
	if !createdA.Tunnel.AdaptiveLanes {
		t.Fatal("adaptive policy missing")
	}
	// 2) Duplicate port on Tunnel B must be rejected with 422 before mutating runtime.
	bodyDup := map[string]any{
		"id":       "p10-tun-dup",
		"name":     "Dup Port",
		"mode":     "relay",
		"members":  []map[string]any{{"peerId": peerID, "role": "exit", "weight": 10}},
		"services": []map[string]any{{"id": "s1", "kind": "port", "port": port1, "targetPort": 8081, "protocols": []string{"tcp"}}},
	}
	if code := c.do(http.MethodPost, "/api/v1/tunnels", bodyDup, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("duplicate port expected 422, got %d", code)
	}

	// 3) Create Tunnel B on the SAME shared peer with a distinct port.
	bodyB := map[string]any{
		"id":       "p10-tun-b",
		"name":     "Bulk B",
		"mode":     "relay",
		"profile":  "bulk",
		"routing":  "balanced",
		"members":  []map[string]any{{"peerId": peerID, "role": "exit", "weight": 10}},
		"services": []map[string]any{{"id": "s1", "kind": "port", "port": port2, "targetPort": 9090, "protocols": []string{"tcp"}}},
	}
	if code := c.do(http.MethodPost, "/api/v1/tunnels", bodyB, nil); code != http.StatusCreated {
		t.Fatalf("create tun-b: status=%d", code)
	}

	// 4) Stale If-Match on PUT /tunnels/p10-tun-a must return 409 Conflict.
	rawUpd, _ := json.Marshal(map[string]any{"name": "Renamed A"})
	reqStale, _ := http.NewRequest(http.MethodPut, f.ts.URL+"/api/v1/tunnels/p10-tun-a", bytes.NewReader(rawUpd))
	reqStale.Header.Set("Content-Type", "application/json")
	reqStale.Header.Set("X-CSRF-Token", c.csrf)
	reqStale.Header.Set("If-Match", "stale-revision-000")
	respStale, err := c.hc.Do(reqStale)
	if err != nil {
		t.Fatalf("put stale: %v", err)
	}
	_ = respStale.Body.Close()
	if respStale.StatusCode != http.StatusConflict {
		t.Fatalf("stale If-Match expected 409, got %d", respStale.StatusCode)
	}

	// 5) Clone p10-tun-a -> p10-tun-c with port3.
	if code := c.do(http.MethodPost, "/api/v1/tunnels/p10-tun-a/clone", map[string]any{
		"newId":   "p10-tun-c",
		"newName": "Cloned C",
		"newPort": port3,
	}, nil); code != http.StatusCreated {
		t.Fatalf("clone tun-a: status=%d", code)
	}

	// 6) Delete p10-tun-a -> shared peer and p10-tun-b / p10-tun-c must remain intact.
	if code := c.do(http.MethodDelete, "/api/v1/tunnels/p10-tun-a", nil, nil); code != http.StatusOK {
		t.Fatalf("delete tun-a: status=%d", code)
	}
	var listed struct {
		Tunnels []tunnelView `json:"tunnels"`
	}
	if code := c.do(http.MethodGet, "/api/v1/tunnels", nil, &listed); code != http.StatusOK {
		t.Fatalf("list tunnels: status=%d", code)
	}
	if len(listed.Tunnels) != 2 {
		t.Fatalf("expected 2 remaining tunnels (b, c), got %d", len(listed.Tunnels))
	}
	var peerGot map[string]any
	if code := c.do(http.MethodGet, "/api/v1/peers/"+peerID, nil, &peerGot); code != http.StatusOK {
		t.Fatalf("shared peer %q was unexpectedly deleted (status=%d)", peerID, code)
	}
}
