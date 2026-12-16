package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"marmot/internal/config"
)

func TestCmdSetupWritesValidConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "marmot.toml")
	keyPath := filepath.Join(dir, "identity.key")

	// Simulate interactive input: nodeID, role, apiPort, ports, udpMask, peerID(empty).
	input := strings.Join([]string{
		"iran-gw-1",
		"relay",
		"7443",
		"443, 8443",
		"my-udp-secret",
		"",
	}, "\n") + "\n"

	var out bytes.Buffer
	err := cmdSetup([]string{"-config", cfgPath, "-key", keyPath, "-data", dir, "-web", dir}, strings.NewReader(input), &out)
	if err != nil {
		t.Fatalf("cmdSetup failed: %v\n%s", err, out.String())
	}
	loaded, err := config.LoadFile(cfgPath)
	if err != nil {
		t.Fatalf("LoadFile failed: %v", err)
	}
	if loaded.Config.Node.ID != "iran-gw-1" || loaded.Config.Node.Role != "relay" {
		t.Fatalf("unexpected node config: %+v", loaded.Config.Node)
	}
	if len(loaded.Config.Steering.TunneledPorts) != 2 {
		t.Fatalf("unexpected ports: %+v", loaded.Config.Steering.TunneledPorts)
	}
}
