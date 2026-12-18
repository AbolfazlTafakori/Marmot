package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/link"
	"marmot/internal/node"
	"marmot/internal/store"

	_ "marmot/internal/transport/udp"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newNamedFixture(t *testing.T, nodeID string, logBuf *syncBuf) *fixture {
	t.Helper()
	f := &fixture{t: t, dir: t.TempDir()}
	web := filepath.Join(f.dir, "web")
	_ = os.MkdirAll(web, 0o755)
	_ = os.WriteFile(filepath.Join(web, "index.html"), []byte("<!doctype html><title>Marmot</title>"), 0o644)

	id, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(f.dir, "identity.key")
	if err := id.SaveIdentity(keyFile); err != nil {
		t.Fatal(err)
	}
	f.userPrt = freePort(t)
	toml := fmt.Sprintf(`[node]
id = %q
identity_key_file = %q
[local]
ipv4_pool = ["127.0.0.1"]
[api]
listen = "127.0.0.1:%d"
data_dir = %q
web_root = %q
`, nodeID, filepath.ToSlash(keyFile), freePort(t), filepath.ToSlash(filepath.Join(f.dir, "data")), filepath.ToSlash(web))
	f.cfgPath = filepath.Join(f.dir, "marmot.toml")
	if err := os.WriteFile(f.cfgPath, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.LoadFile(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewJSONHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	f.node, err = node.New(loaded.Config, id, node.Options{Version: "test", Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.node.Start(); err != nil {
		t.Fatal(err)
	}
	f.store, err = store.Open(context.Background(), loaded.Config.API.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	f.addAdmin("root", ownerPassword, store.RoleOwner)
	f.srv, err = New(Config{Node: f.node, Store: f.store, ConfigPath: f.cfgPath, Logger: logger, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	f.ts = httptest.NewServer(f.srv.Handler())
	t.Cleanup(func() {
		f.ts.Close()
		_ = f.node.Stop()
		_ = f.store.Close()
	})
	return f
}

func TestPanelSymmetricPairingReplayExpiryAndSecretRedaction(t *testing.T) {
	var logs syncBuf
	fA := newNamedFixture(t, "iran-panel-01", &logs)
	fB := newNamedFixture(t, "kharej-panel-01", &logs)

	cA := fA.login("root", ownerPassword)
	cB := fB.login("root", ownerPassword)

	// 1. Run Wizard on Node A (reverse, allweather).
	var wizA tunnelWizardResponse
	spec := link.TunnelSpec{
		Name:       "kharej-placeholder",
		Topology:   "reverse",
		Preset:     "allweather",
		PublicHost: "127.0.0.1",
		Ports:      []link.PortMapping{{Port: fA.userPrt, TargetPort: fA.userPrt}},
		ProxyV2:    true,
	}
	if code := cA.do("POST", "/api/v1/tunnels/wizard", spec, &wizA); code != 201 {
		t.Fatalf("wizard status = %d, want 201", code)
	}

	// Verify zero private seed in emitted URI.
	rest, _ := strings.CutPrefix(wizA.URI, link.Prefix)
	bodyB64, _, _ := strings.Cut(rest, ".")
	rawBody, err := base64.RawURLEncoding.DecodeString(bodyB64)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(rawBody)), "seed") {
		t.Fatalf("emitted URI leaked seed field: %s", string(rawBody))
	}

	// Extract generated mask secret from Node A's running config to verify it never leaks.
	var maskSecret string
	for _, tl := range fA.node.Config().TransportListen {
		if m, ok := tl.Options["mask"].(string); ok && m != "" {
			maskSecret = m
			break
		}
	}
	if maskSecret == "" {
		t.Fatal("expected generated UDP mask secret on Node A")
	}

	// 2. Join on Node B via Panel API -> must return Node B's signed reverse link.
	var joinB tunnelWizardResponse
	if code := cB.do("POST", "/api/v1/tunnels/join", tunnelJoinRequest{URI: wizA.URI}, &joinB); code != 200 {
		t.Fatalf("join on Node B status = %d, want 200", code)
	}
	if !strings.HasPrefix(joinB.URI, link.Prefix) || joinB.URI == wizA.URI {
		t.Fatalf("expected distinct reverse return URI from Node B, got %q", joinB.URI)
	}

	// 3. Replay check: applying the same URI a second time must be rejected.
	var errResp map[string]any
	if code := cB.do("POST", "/api/v1/tunnels/join", tunnelJoinRequest{URI: wizA.URI}, &errResp); code != 400 {
		t.Fatalf("replay join status = %d, want 400 (%+v)", code, errResp)
	}

	// 4. Expiry check: advance Node B's clock past LinkTTL for a newly exported link.
	var linkExport tunnelWizardResponse
	if code := cA.do("GET", "/api/v1/tunnels/kharej-placeholder/link", nil, &linkExport); code != 200 {
		t.Fatalf("export link status = %d", code)
	}
	origNow := fB.srv.now
	fB.srv.now = func() time.Time { return time.Now().Add(link.LinkTTL + 2*time.Minute) }
	if code := cB.do("POST", "/api/v1/tunnels/join", tunnelJoinRequest{URI: linkExport.URI}, &errResp); code != 400 {
		t.Fatalf("expired link join status = %d, want 400 (%+v)", code, errResp)
	}
	fB.srv.now = origNow

	// 5. Complete symmetric pairing: paste Node B's return link onto Node A!
	var joinA tunnelWizardResponse
	if code := cA.do("POST", "/api/v1/tunnels/join", tunnelJoinRequest{URI: joinB.URI}, &joinA); code != 200 {
		t.Fatalf("return join on Node A status = %d, want 200", code)
	}

	// 6. Wait for the two live nodes to complete their real Noise IK v2 handshake!
	deadline := time.Now().Add(6 * time.Second)
	pairedUp := false
	for time.Now().Before(deadline) {
		stA := fA.node.Snapshot()
		stB := fB.node.Snapshot()
		if len(stA.Peers) == 1 && stA.Peers[0].State == node.PeerUp &&
			len(stB.Peers) == 1 && stB.Peers[0].State == node.PeerUp {
			pairedUp = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !pairedUp {
		t.Fatalf("live nodes failed to reach PeerUp after symmetric panel pairing: A=%+v B=%+v\nLOGS:\n%s",
			fA.node.Snapshot().Peers, fB.node.Snapshot().Peers, logs.String())
	}

	// 7. Verify secret redaction in logs and config revision history files on both nodes.
	var revs []configRevisionView
	if code := cA.do("GET", "/api/v1/config/history", nil, &revs); code != 200 || len(revs) == 0 {
		t.Fatalf("config history status = %d revs = %+v", code, revs)
	}
	for _, f := range []*fixture{fA, fB} {
		histDir := f.srv.historyDir()
		entries, err := os.ReadDir(histDir)
		if err != nil || len(entries) == 0 {
			t.Fatalf("read history dir %s: %v (entries=%d)", histDir, err, len(entries))
		}
		for _, e := range entries {
			content, err := os.ReadFile(filepath.Join(histDir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			text := string(content)
			if strings.Contains(text, maskSecret) {
				t.Fatalf("history file %s leaked mask secret %q:\n%s", e.Name(), maskSecret, text)
			}
			if strings.Contains(text, link.Prefix) {
				t.Fatalf("history file %s leaked pairing URI:\n%s", e.Name(), text)
			}
		}
	}

	allLogs := logs.String()
	if strings.Contains(allLogs, maskSecret) {
		t.Fatalf("debug logs leaked mask secret %q", maskSecret)
	}
	if strings.Contains(allLogs, link.Prefix) {
		t.Fatalf("debug logs leaked pairing URI payload")
	}
	var unused json.RawMessage
	if code := cB.do("GET", "/api/v1/system/sysctl", nil, &unused); code != 200 {
		t.Fatalf("sysctl get status = %d", code)
	}
}
