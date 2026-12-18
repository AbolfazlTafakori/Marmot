package api

import (
	"net/http"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

func TestPhase04TunnelsAPICreateStopStartDeletePreservesSharedPeer(t *testing.T) {
	f := newFixture(t)
	c := f.login("root", ownerPassword)

	// Create one shared peer first via POST /api/v1/peers.
	peerID := "shared-peer-1"
	pid, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	peerReq := map[string]any{
		"id":        peerID,
		"publicKey": config.FormatPublicKey(pid.PublicKey()),
		"weight":    2,
		"ipv4Pool":  []string{"198.51.100.10"},
		"endpoints": []map[string]any{{
			"transport": "tls",
			"direction": "outbound",
			"ports":     []uint16{9443},
		}},
	}
	if code := c.do(http.MethodPost, "/api/v1/peers", peerReq, nil); code != http.StatusCreated {
		t.Fatalf("POST /peers status %d", code)
	}

	p1 := freePort(t)
	p2 := freePort(t)

	// Create two independent tunnels sharing the same peer!
	for _, spec := range []struct {
		id   string
		name string
		port uint16
	}{
		{"tun-alpha", "Alpha", p1},
		{"tun-beta", "Beta", p2},
	} {
		req := map[string]any{
			"id":      spec.id,
			"name":    spec.name,
			"mode":    "relay",
			"profile": "stable",
			"members": []map[string]any{{"peerId": peerID, "role": "exit", "weight": 2}},
			"services": []map[string]any{{
				"id": "svc-" + spec.id, "kind": "port", "port": spec.port, "targetPort": spec.port,
				"protocols": []string{"tcp"}, "class": "tunneled",
			}},
		}
		var response errorView
		if code := c.do(http.MethodPost, "/api/v1/tunnels", req, &response); code != http.StatusCreated {
			t.Fatalf("POST /tunnels (%s) status %d: %+v", spec.id, code, response)
		}
	}

	// List tunnels and verify both exist.
	var listResp struct {
		Tunnels []tunnelView `json:"tunnels"`
	}
	if code := c.do(http.MethodGet, "/api/v1/tunnels", nil, &listResp); code != http.StatusOK {
		t.Fatalf("GET /tunnels status %d", code)
	}
	if len(listResp.Tunnels) != 2 {
		t.Fatalf("expected 2 tunnels, got %d", len(listResp.Tunnels))
	}

	// Stop tun-alpha independently -> tun-alpha=stopped, tun-beta remains enabled.
	var stopped tunnelView
	if code := c.do(http.MethodPost, "/api/v1/tunnels/tun-alpha/stop", nil, &stopped); code != http.StatusOK {
		t.Fatalf("POST /tunnels/tun-alpha/stop status %d", code)
	}
	if stopped.State != "stopped" || stopped.Enabled {
		t.Fatalf("expected stopped tunnel, got %+v", stopped)
	}

	// Start tun-alpha independently again.
	var started tunnelView
	if code := c.do(http.MethodPost, "/api/v1/tunnels/tun-alpha/start", nil, &started); code != http.StatusOK {
		t.Fatalf("POST /tunnels/tun-alpha/start status %d", code)
	}
	if !started.Enabled {
		t.Fatalf("expected started tunnel enabled=true, got %+v", started)
	}

	// Delete tun-alpha -> must NOT delete the shared peer or tun-beta!
	if code := c.do(http.MethodDelete, "/api/v1/tunnels/tun-alpha", nil, nil); code != http.StatusOK {
		t.Fatalf("DELETE /tunnels/tun-alpha status %d", code)
	}

	var listResp2 struct {
		Tunnels []tunnelView `json:"tunnels"`
	}
	if code := c.do(http.MethodGet, "/api/v1/tunnels", nil, &listResp2); code != http.StatusOK {
		t.Fatalf("GET /tunnels status %d", code)
	}
	if len(listResp2.Tunnels) != 1 || listResp2.Tunnels[0].ID != "tun-beta" {
		t.Fatalf("expected only tun-beta left, got %+v", listResp2.Tunnels)
	}

	var peerList []struct {
		ID string `json:"id"`
	}
	if code := c.do(http.MethodGet, "/api/v1/peers", nil, &peerList); code != http.StatusOK {
		t.Fatalf("GET /peers status %d", code)
	}
	if len(peerList) != 1 || peerList[0].ID != peerID {
		t.Fatalf("deleting tunnel must not delete shared peer %q, got %+v", peerID, peerList)
	}
}
