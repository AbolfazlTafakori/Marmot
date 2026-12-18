package api

import (
	"fmt"
	"net"
	"os"
	"strings"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

// TestR07BusyPortReloadRollsBackDiskAndReturnsError reproduces the R07 defect
// where api/config_writer.go wrote the new config to disk before calling
// Node.Reload and downgraded operational Reload errors (such as bind conflicts)
// into 200 OK warnings.
func TestR07BusyPortReloadRollsBackDiskAndReturnsError(t *testing.T) {
	f := newFixture(t)
	c := f.login("root", ownerPassword)

	pid, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if code := c.do("POST", "/api/v1/peers", map[string]any{
		"id":        "peer-a",
		"publicKey": config.FormatPublicKey(pid.PublicKey()),
		"ipv4Pool":  []string{"127.0.0.1"},
		"endpoints": []map[string]any{{"transport": "tcp", "ports": []int{int(freeTCPUDPPort(t))}}},
	}, nil); code != 201 {
		t.Fatalf("create peer-a: %d", code)
	}

	// 1) Create a healthy tunnel on a free port.
	goodPort := freeTCPUDPPort(t)
	createReq := map[string]any{
		"id":      "tun-r07-ok",
		"name":    "Healthy R07",
		"mode":    "relay",
		"profile": "stable",
		"members": []map[string]any{{"peerId": "peer-a", "role": "exit", "weight": 1}},
		"services": []map[string]any{{
			"id": "svc-ok", "kind": "port", "port": goodPort, "targetPort": 9001, "protocols": []string{"tcp"},
		}},
	}
	var created map[string]any
	if code := c.do("POST", "/api/v1/tunnels", createReq, &created); code != 201 {
		t.Fatalf("create healthy tunnel: got %d %+v", code, created)
	}
	healthyDisk, err := os.ReadFile(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	// 2) Occupy a port externally so Node.Reload MUST fail to bind it.
	busyLn, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer busyLn.Close()
	busyPort := busyLn.Addr().(*net.TCPAddr).Port

	// 3) Attempt to create a second tunnel on busyPort.
	badReq := map[string]any{
		"id":      "tun-r07-bad",
		"name":    "Conflict R07",
		"mode":    "relay",
		"profile": "stable",
		"members": []map[string]any{{"peerId": "peer-a", "role": "exit", "weight": 1}},
		"services": []map[string]any{{
			"id": "svc-bad", "kind": "port", "port": busyPort, "targetPort": 9002, "protocols": []string{"tcp"},
		}},
	}
	var errResp errorView
	code := c.do("POST", "/api/v1/tunnels", badReq, &errResp)
	if code != 409 || errResp.Code != "reload_failed" {
		t.Fatalf("expected 409 reload_failed on busy port, got HTTP %d %+v", code, errResp)
	}

	// 4) On-disk config MUST NOT contain the failed tunnel or busyPort.
	afterDisk, err := os.ReadFile(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(afterDisk), "tun-r07-bad") || strings.Contains(string(afterDisk), fmt.Sprintf("port = %d", busyPort)) {
		t.Fatalf("failed reload left broken config on disk:\n%s", string(afterDisk))
	}
	if string(afterDisk) != string(healthyDisk) {
		t.Fatalf("disk config was not rolled back to previous healthy state")
	}

	// 5) Healthy tunnel MUST still be active in runtime and API.
	var list struct {
		Tunnels []struct {
			ID string `json:"id"`
		} `json:"tunnels"`
	}
	if code := c.do("GET", "/api/v1/tunnels", nil, &list); code != 200 {
		t.Fatalf("list tunnels after rollback: %d", code)
	}
	foundOK := false
	for _, ts := range list.Tunnels {
		if ts.ID == "tun-r07-bad" {
			t.Fatal("failed tunnel leaked into live runtime after rollback")
		}
		if ts.ID == "tun-r07-ok" {
			foundOK = true
		}
	}
	if !foundOK {
		t.Fatal("healthy tunnel disappeared after failed sibling reload")
	}
}

// TestR07RevocationNotUndoneByRollback verifies R07.3: when a config change
// revokes a peer AND triggers an operational bind failure on another port,
// rollback MUST NOT re-grant access to the revoked peer.
func TestR07RevocationNotUndoneByRollback(t *testing.T) {
	f := newFixture(t)
	c := f.login("root", ownerPassword)

	pidA, _ := crypto.GenerateIdentity()
	pidRevoked, _ := crypto.GenerateIdentity()
	for _, p := range []struct {
		id  string
		pub string
	}{
		{"peer-keep", config.FormatPublicKey(pidA.PublicKey())},
		{"peer-revoke", config.FormatPublicKey(pidRevoked.PublicKey())},
	} {
		if code := c.do("POST", "/api/v1/peers", map[string]any{
			"id":        p.id,
			"publicKey": p.pub,
			"ipv4Pool":  []string{"127.0.0.1"},
			"endpoints": []map[string]any{{"transport": "tcp", "ports": []int{int(freeTCPUDPPort(t))}}},
		}, nil); code != 201 {
			t.Fatalf("create %s: %d", p.id, code)
		}
	}

	// Hold a port externally to force a bind failure.
	busyLn, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer busyLn.Close()
	busyPort := busyLn.Addr().(*net.TCPAddr).Port

	raw, err := os.ReadFile(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	// Remove peer-revoke AND add a busy steering port in one PUT /config.
	var kept []config.Peer
	for _, p := range loaded.Config.Peers {
		if p.ID != "peer-revoke" {
			kept = append(kept, p)
		}
	}
	loaded.Config.Peers = kept
	loaded.Config.Steering.TunneledPorts = append(loaded.Config.Steering.TunneledPorts, uint16(busyPort))
	nextTOML, err := config.Marshal(loaded.Config)
	if err != nil {
		t.Fatal(err)
	}

	var errResp errorView
	code := c.do("PUT", "/api/v1/config", map[string]any{
		"version": config.Version(raw),
		"toml":    string(nextTOML),
	}, &errResp)
	if code != 409 || errResp.Code != "reload_failed" {
		t.Fatalf("expected 409 reload_failed, got %d %+v", code, errResp)
	}

	// Verify peer-revoke is STILL revoked in both runtime and disk.
	afterDisk, _ := os.ReadFile(f.cfgPath)
	if strings.Contains(string(afterDisk), "peer-revoke") {
		t.Fatalf("rollback re-granted revoked peer on disk:\n%s", string(afterDisk))
	}
	for _, p := range f.node.Config().Peers {
		if p.ID == "peer-revoke" {
			t.Fatal("rollback re-granted revoked peer in runtime")
		}
	}
}

// TestR07CrashRecoveryLastKnownGood verifies R07.3-4: RecoverConfigFile
// idempotently reconciles leftover .pending journals and restores a corrupted
// marmot.toml from its last-known-good (.lkg) backup.
func TestR07CrashRecoveryLastKnownGood(t *testing.T) {
	f := newFixture(t)
	lkgBytes, err := os.ReadFile(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.cfgPath+".lkg", lkgBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.cfgPath+".pending", []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Simulate crash corrupting primary config file.
	if err := os.WriteFile(f.cfgPath, []byte("[[broken toml"), 0o600); err != nil {
		t.Fatal(err)
	}

	recovered, err := RecoverConfigFile(f.cfgPath)
	if err != nil || !recovered {
		t.Fatalf("RecoverConfigFile got (%v, %v), want (true, nil)", recovered, err)
	}
	restored, err := os.ReadFile(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != string(lkgBytes) {
		t.Fatal("restored config does not match lkg backup")
	}
	if _, err := os.Stat(f.cfgPath + ".pending"); !os.IsNotExist(err) {
		t.Fatalf("stale .pending file was not cleaned up: %v", err)
	}

	// Second call must be idempotent (no-op).
	recovered2, err := RecoverConfigFile(f.cfgPath)
	if err != nil || recovered2 {
		t.Fatalf("second RecoverConfigFile got (%v, %v), want (false, nil)", recovered2, err)
	}
}
