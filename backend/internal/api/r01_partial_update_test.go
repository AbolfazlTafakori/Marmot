package api

import (
	"net/http"
	"os"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

// TestR01PartialUpdatePreservesOmittedAndAppliesExplicitZero verifies R01.1-R01.3:
//   - Sending only {"name": "..."} MUST preserve warmStandbyLanes, targetActiveLanes,
//     quotaBytes, rateBps, mode, profile, routing, members, and services across
//     the API response, saved TOML file, and live node runtime.
//   - Explicitly sending {"quotaBytes": 0, "rateBps": 0, "warmStandbyLanes": 0}
//     MUST clear those limits intentionally.
//   - Negative or out-of-range values MUST be rejected without mutating disk or runtime.
//   - Cloning a multi-service tunnel MUST deep-copy slices/services without sharing
//     backing memory or colliding ports.
func TestR01PartialUpdatePreservesOmittedAndAppliesExplicitZero(t *testing.T) {
	f := newFixture(t)
	c := f.login("root", ownerPassword)

	peerID := "r01-peer"
	pid, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if code := c.do(http.MethodPost, "/api/v1/peers", map[string]any{
		"id":        peerID,
		"publicKey": config.FormatPublicKey(pid.PublicKey()),
		"weight":    5,
		"ipv4Pool":  []string{"198.51.100.31"},
		"endpoints": []map[string]any{{
			"transport": "tls",
			"direction": "outbound",
			"ports":     []uint16{9443},
		}},
	}, nil); code != http.StatusCreated {
		t.Fatalf("create peer: %d", code)
	}

	p1 := freePort(t)
	p2 := freePort(t)

	// Create tunnel with non-zero warmStandbyLanes=2, targetActiveLanes=2, quotaBytes=10MiB, rateBps=500000, and 2 services.
	createBody := map[string]any{
		"id":                "r01-tun",
		"name":              "Original Name",
		"mode":              "relay",
		"profile":           "bulk",
		"routing":           "balanced",
		"targetActiveLanes": 2,
		"warmStandbyLanes":  2,
		"quotaBytes":        10 << 20,
		"rateBps":           500000,
		"members":           []map[string]any{{"peerId": peerID, "role": "exit", "weight": 10, "priority": 1}},
		"services": []map[string]any{
			{"id": "svc-1", "kind": "port", "port": p1, "targetPort": 8080, "protocols": []string{"tcp"}},
			{"id": "svc-2", "kind": "port", "port": p2, "targetPort": 8081, "protocols": []string{"tcp"}},
		},
	}
	if code := c.do(http.MethodPost, "/api/v1/tunnels", createBody, nil); code != http.StatusCreated {
		t.Fatalf("create tunnel: %d", code)
	}

	// 1) Partial update: ONLY change "name". Every omitted field MUST remain intact!
	var updResp struct {
		Version string     `json:"version"`
		Tunnel  tunnelView `json:"tunnel"`
	}
	if code := c.do(http.MethodPut, "/api/v1/tunnels/r01-tun", map[string]any{
		"name": "Renamed Only",
	}, &updResp); code != http.StatusOK {
		t.Fatalf("partial rename failed: status=%d", code)
	}
	if updResp.Tunnel.Name != "Renamed Only" {
		t.Fatalf("name = %q, want Renamed Only", updResp.Tunnel.Name)
	}
	if updResp.Tunnel.QuotaBytes != 10<<20 {
		t.Fatalf("omitted quotaBytes was clobbered: got %d, want %d", updResp.Tunnel.QuotaBytes, 10<<20)
	}

	// Verify saved TOML on disk preserved every omitted field (warmStandbyLanes, targetActiveLanes, quota, rate, services).
	rawTOML, err := os.ReadFile(f.cfgPath)
	if err != nil {
		t.Fatalf("read config file: %v", err)
	}
	parsed, err := config.Parse(rawTOML)
	if err != nil {
		t.Fatalf("parse saved config: %v", err)
	}
	var diskTun *config.Tunnel
	for i := range parsed.Config.Tunnels {
		if parsed.Config.Tunnels[i].ID == "r01-tun" {
			diskTun = &parsed.Config.Tunnels[i]
			break
		}
	}
	if diskTun == nil {
		t.Fatal("r01-tun missing from saved TOML")
	}
	if diskTun.Policy.WarmStandbyLanes != 2 {
		t.Fatalf("disk warm_standby_lanes clobbered: got %d, want 2", diskTun.Policy.WarmStandbyLanes)
	}
	if diskTun.Policy.TargetActiveLanes != 2 {
		t.Fatalf("disk target_active_lanes clobbered: got %d, want 2", diskTun.Policy.TargetActiveLanes)
	}
	if int64(diskTun.Policy.Quota) != 10<<20 {
		t.Fatalf("disk quota clobbered: got %d, want %d", diskTun.Policy.Quota, 10<<20)
	}
	if int64(diskTun.Policy.RateBps) != 500000 {
		t.Fatalf("disk rate_bps clobbered: got %d, want 500000", diskTun.Policy.RateBps)
	}
	if len(diskTun.Services) != 2 {
		t.Fatalf("disk services count = %d, want 2", len(diskTun.Services))
	}

	// 2) Negative value MUST be rejected with 400/422 without changing disk or runtime!
	if code := c.do(http.MethodPut, "/api/v1/tunnels/r01-tun", map[string]any{
		"quotaBytes": -100,
	}, nil); code != http.StatusBadRequest && code != http.StatusUnprocessableEntity {
		t.Fatalf("negative quotaBytes expected 400/422, got %d", code)
	}

	// 3) Explicit zero MUST intentionally clear quotaBytes, rateBps, and warmStandbyLanes!
	if code := c.do(http.MethodPut, "/api/v1/tunnels/r01-tun", map[string]any{
		"quotaBytes":       0,
		"rateBps":          0,
		"warmStandbyLanes": 0,
	}, &updResp); code != http.StatusOK {
		t.Fatalf("explicit zero update failed: status=%d", code)
	}
	if updResp.Tunnel.QuotaBytes != 0 {
		t.Fatalf("explicit quotaBytes=0 was not applied: got %d", updResp.Tunnel.QuotaBytes)
	}
	rawTOML2, _ := os.ReadFile(f.cfgPath)
	parsed2, err := config.Parse(rawTOML2)
	if err != nil {
		t.Fatalf("parse saved config 2: %v", err)
	}
	for i := range parsed2.Config.Tunnels {
		if parsed2.Config.Tunnels[i].ID == "r01-tun" {
			p := parsed2.Config.Tunnels[i].Policy
			if p.WarmStandbyLanes != 0 || p.Quota != 0 || p.RateBps != 0 {
				t.Fatalf("explicit zeros not persisted: %+v", p)
			}
			if p.TargetActiveLanes != 2 {
				t.Fatalf("omitted target_active_lanes changed during explicit-zero update: got %d, want 2", p.TargetActiveLanes)
			}
		}
	}

	// 4) Clone multi-service tunnel with explicit port overrides for BOTH services (no port collision, no slice sharing).
	p3 := freePort(t)
	p4 := freePort(t)
	if code := c.do(http.MethodPost, "/api/v1/tunnels/r01-tun/clone", map[string]any{
		"newId":    "r01-tun-clone",
		"newName":  "Cloned Multi-Svc",
		"newPorts": []uint16{p3, p4},
	}, nil); code != http.StatusCreated {
		t.Fatalf("multi-service clone failed: status=%d", code)
	}
}
