package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

func TestPhase05IdempotencyKeyReplayAndConflict(t *testing.T) {
	f := newFixture(t)
	c := f.login("root", ownerPassword)

	// Create a shared peer.
	pid, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	peerReq := map[string]any{
		"id":        "idemp-peer",
		"publicKey": config.FormatPublicKey(pid.PublicKey()),
		"weight":    1,
		"ipv4Pool":  []string{"198.51.100.20"},
		"endpoints": []map[string]any{{"transport": "tls", "direction": "outbound", "ports": []uint16{9443}}},
	}
	if code := c.do(http.MethodPost, "/api/v1/peers", peerReq, nil); code != http.StatusCreated {
		t.Fatalf("POST /peers status %d", code)
	}

	p1 := freePort(t)
	p2 := freePort(t)

	postWithKey := func(key string, payload map[string]any) (int, string, []byte) {
		b, _ := json.Marshal(payload)
		req, err := http.NewRequest(http.MethodPost, f.ts.URL+"/api/v1/tunnels", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", c.csrf)
		req.Header.Set(idempotencyHeader, key)
		resp, err := c.hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out bytes.Buffer
		_, _ = out.ReadFrom(resp.Body)
		return resp.StatusCode, resp.Header.Get("X-Idempotency-Replayed"), out.Bytes()
	}

	payload1 := map[string]any{
		"id":      "tun-idemp-1",
		"name":    "Idemp One",
		"mode":    "relay",
		"members": []map[string]any{{"peerId": "idemp-peer", "role": "exit", "weight": 1}},
		"services": []map[string]any{{
			"id": "s1", "kind": "port", "port": p1, "targetPort": p1, "protocols": []string{"tcp"}, "class": "tunneled",
		}},
	}

	// 1. First request succeeds (201, not replayed).
	code1, rep1, body1 := postWithKey("op-browser-retry-1", payload1)
	if code1 != http.StatusCreated || rep1 != "" {
		t.Fatalf("first call: code=%d replayed=%q body=%s", code1, rep1, body1)
	}

	// 2. Simulated browser drop & retry with SAME key and SAME payload -> replayed 201, NO second tunnel!
	code2, rep2, body2 := postWithKey("op-browser-retry-1", payload1)
	if code2 != http.StatusCreated || rep2 != "true" {
		t.Fatalf("replayed call: code=%d replayed=%q body=%s", code2, rep2, body2)
	}
	if !bytes.Equal(body1, body2) {
		t.Fatalf("replayed body differed: %s vs %s", body1, body2)
	}

	// 3. Reusing the SAME key with a DIFFERENT payload -> 409 Conflict!
	payload2 := map[string]any{
		"id":      "tun-idemp-2",
		"name":    "Different",
		"mode":    "relay",
		"members": []map[string]any{{"peerId": "idemp-peer", "role": "exit", "weight": 1}},
		"services": []map[string]any{{
			"id": "s2", "kind": "port", "port": p2, "targetPort": p2, "protocols": []string{"tcp"}, "class": "tunneled",
		}},
	}
	code3, _, _ := postWithKey("op-browser-retry-1", payload2)
	if code3 != http.StatusConflict {
		t.Fatalf("conflicting payload with same key: got status %d, want 409", code3)
	}

	// Verify exactly 1 tunnel exists.
	var listResp struct {
		Tunnels []tunnelView `json:"tunnels"`
	}
	if code := c.do(http.MethodGet, "/api/v1/tunnels", nil, &listResp); code != http.StatusOK {
		t.Fatalf("GET /tunnels status %d", code)
	}
	if len(listResp.Tunnels) != 1 || listResp.Tunnels[0].ID != "tun-idemp-1" {
		t.Fatalf("expected exactly 1 tunnel, got %+v", listResp.Tunnels)
	}
}
