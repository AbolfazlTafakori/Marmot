package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

func setupR02Peer(t *testing.T, f *fixture, c *client) string {
	t.Helper()
	peerID := "r02-peer"
	pid, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if code := c.do(http.MethodPost, "/api/v1/peers", map[string]any{
		"id":        peerID,
		"publicKey": config.FormatPublicKey(pid.PublicKey()),
		"weight":    5,
		"ipv4Pool":  []string{"198.51.100.32"},
		"endpoints": []map[string]any{{
			"transport": "tls",
			"direction": "outbound",
			"ports":     []uint16{9443},
		}},
	}, nil); code != http.StatusCreated {
		t.Fatalf("create peer: %d", code)
	}
	return peerID
}

// TestR02ConcurrentIdempotency20RequestsSingleSideEffect fires 20 concurrent
// identical POST /api/v1/tunnels requests with the same X-Idempotency-Key behind
// a barrier and verifies:
//   - All 20 return 201 with the exact same tunnel ID (1 original + 19 replayed)
//   - Exactly 1 tunnel exists on disk
//   - Oversized body (>1 MiB) is rejected with 413 (never silently truncated)
func TestR02ConcurrentIdempotency20RequestsSingleSideEffect(t *testing.T) {
	f := newFixture(t)
	c := f.login("root", ownerPassword)
	peerID := setupR02Peer(t, f, c)

	port := freePort(t)
	payload, _ := json.Marshal(map[string]any{
		"id":       "r02-idemp-tun",
		"name":     "Idemp Tunnel",
		"mode":     "relay",
		"members":  []map[string]any{{"peerId": peerID, "role": "exit", "weight": 10}},
		"services": []map[string]any{{"id": "s1", "kind": "port", "port": port, "targetPort": 8080, "protocols": []string{"tcp"}}},
	})

	const workers = 20
	start := make(chan struct{})
	var wg sync.WaitGroup
	codes := make([]int, workers)
	replayed := make([]bool, workers)

	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			req, _ := http.NewRequest(http.MethodPost, f.ts.URL+"/api/v1/tunnels", bytes.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-CSRF-Token", c.csrf)
			req.Header.Set("X-Idempotency-Key", "r02-burst-key-001")
			resp, err := c.hc.Do(req)
			if err != nil {
				t.Errorf("worker %d err: %v", idx, err)
				return
			}
			defer resp.Body.Close()
			codes[idx] = resp.StatusCode
			replayed[idx] = resp.Header.Get("X-Idempotency-Replayed") == "true"
		}(i)
	}
	close(start)
	wg.Wait()

	nonReplayed := 0
	for i, code := range codes {
		if code != http.StatusCreated {
			t.Fatalf("worker %d got status %d, want 201 (codes=%v)", i, code, codes)
		}
		if !replayed[i] {
			nonReplayed++
		}
	}
	if nonReplayed != 1 {
		t.Fatalf("expected exactly 1 primary execution and 19 replays, got %d non-replayed", nonReplayed)
	}

	// Verify disk TOML has exactly 1 r02-idemp-tun.
	raw, err := os.ReadFile(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := config.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for i := range parsed.Config.Tunnels {
		if parsed.Config.Tunnels[i].ID == "r02-idemp-tun" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("disk tunnel count = %d, want 1", count)
	}

	// Oversized request body (>1 MiB) MUST be rejected with 413, not silently truncated.
	huge := `{"id":"huge","name":"` + strings.Repeat("x", (1<<20)+1024) + `"}`
	reqHuge, _ := http.NewRequest(http.MethodPost, f.ts.URL+"/api/v1/tunnels", strings.NewReader(huge))
	reqHuge.Header.Set("Content-Type", "application/json")
	reqHuge.Header.Set("X-CSRF-Token", c.csrf)
	reqHuge.Header.Set("X-Idempotency-Key", "r02-huge-key")
	respHuge, err := c.hc.Do(reqHuge)
	if err != nil {
		t.Fatalf("huge req err: %v", err)
	}
	_ = respHuge.Body.Close()
	if respHuge.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body got %d, want 413", respHuge.StatusCode)
	}
}

// TestR02AtomicIfMatchConcurrentUpdates fires 10 concurrent PUTs with the SAME
// If-Match revision and proves that EXACTLY 1 succeeds (200) and the remaining
// 9 are rejected with 409 Conflict.
func TestR02AtomicIfMatchConcurrentUpdates(t *testing.T) {
	f := newFixture(t)
	c := f.login("root", ownerPassword)
	peerID := setupR02Peer(t, f, c)

	var created struct {
		Version string `json:"version"`
	}
	if code := c.do(http.MethodPost, "/api/v1/tunnels", map[string]any{
		"id":       "r02-ifmatch-tun",
		"name":     "Initial",
		"mode":     "relay",
		"members":  []map[string]any{{"peerId": peerID, "role": "exit", "weight": 10}},
		"services": []map[string]any{{"id": "s1", "kind": "port", "port": freePort(t), "targetPort": 8080, "protocols": []string{"tcp"}}},
	}, &created); code != http.StatusCreated {
		t.Fatalf("create tunnel: %d", code)
	}

	const workers = 10
	start := make(chan struct{})
	var wg sync.WaitGroup
	codes := make([]int, workers)

	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			body, _ := json.Marshal(map[string]any{"name": "Winner-" + string(rune('A'+idx))})
			req, _ := http.NewRequest(http.MethodPut, f.ts.URL+"/api/v1/tunnels/r02-ifmatch-tun", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-CSRF-Token", c.csrf)
			req.Header.Set("If-Match", created.Version)
			resp, err := c.hc.Do(req)
			if err != nil {
				t.Errorf("worker %d err: %v", idx, err)
				return
			}
			_ = resp.Body.Close()
			codes[idx] = resp.StatusCode
		}(i)
	}
	close(start)
	wg.Wait()

	okCount, conflictCount := 0, 0
	for _, code := range codes {
		switch code {
		case http.StatusOK:
			okCount++
		case http.StatusConflict:
			conflictCount++
		default:
			t.Fatalf("unexpected status %d in concurrent If-Match (codes=%v)", code, codes)
		}
	}
	if okCount != 1 || conflictCount != workers-1 {
		t.Fatalf("atomic If-Match violated: ok=%d conflict=%d (want 1 and %d)", okCount, conflictCount, workers-1)
	}
}

func TestR02IdempotencySurvivesRestart(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".marmot-idempotency.json")
	now := time.Now()
	st1 := newIdempotencyStore(p)
	_, replayed, conflict, op := st1.acquire("admin|POST|/tunnels|k1", "hash-abc", now)
	if replayed || conflict || op == nil {
		t.Fatalf("unexpected initial acquire: replayed=%v conflict=%v op=%v", replayed, conflict, op)
	}
	st1.complete("admin|POST|/tunnels|k1", op, idempotencyRecord{
		BodyHash: "hash-abc",
		Status:   http.StatusCreated,
		Body:     []byte(`{"ok":true}`),
		Expires:  now.Add(10 * time.Minute),
	}, true, now)

	// Simulate process restart by loading a fresh store from the same path.
	st2 := newIdempotencyStore(p)
	rec, replayed2, conflict2, _ := st2.acquire("admin|POST|/tunnels|k1", "hash-abc", now.Add(time.Second))
	if !replayed2 || conflict2 || rec.Status != http.StatusCreated || string(rec.Body) != `{"ok":true}` {
		t.Fatalf("post-restart replay failed: replayed=%v conflict=%v rec=%+v", replayed2, conflict2, rec)
	}
	// Different payload with same key after restart MUST still return conflict!
	_, _, conflict3, _ := st2.acquire("admin|POST|/tunnels|k1", "hash-different", now.Add(time.Second))
	if !conflict3 {
		t.Fatal("post-restart payload mismatch must return conflict")
	}
}
