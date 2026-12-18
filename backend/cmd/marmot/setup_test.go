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

func TestEmptyPanelSetup(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "identity.key")
	path := filepath.Join(dir, "empty.toml")
	var out bytes.Buffer
	args := []string{"-panel-only", "-config", path, "-id", "fresh-1", "-data", dir, "-key", key}
	run := func(ports string) error {
		return cmdSetup(append(args, "-tcp-listen", ports), strings.NewReader(""), &out)
	}
	if run("") == nil {
		t.Fatal("missing identity accepted")
	}
	if err := cmdSetup([]string{"-config", filepath.Join(dir, "initial.toml"), "-key", key, "-data", dir}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"0", "7443", "65536", "1234,1234", "1,abc"} {
		if run(bad) == nil {
			t.Fatalf("invalid ports accepted %s", bad)
		}
	}
	if err := run("9443,9444"); err != nil {
		t.Fatal(err)
	}
	if run("") == nil {
		t.Fatal("overwrote installed configuration")
	}
	c, err := config.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Config.Peers) != 0 || len(c.Config.Tunnels) != 0 || c.Config.API.Listen != "127.0.0.1:7443" {
		t.Fatal("unexpected initial state")
	}
}
