package main

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marmot/internal/serviceprofile"
)

func TestSettings(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	const name = "marmot-shabdiz@branch"
	p := serviceprofile.Profile{Role: "client", Mode: "shabdiz-tcp", Addr: "192.0.2.1:1194", Peer: "127.0.0.1:3000"}
	if _, err := settings(name, p, root); err == nil {
		t.Fatal("missing keys")
	}
	for i, file := range []string{"private.key", "peer.pub", "token"} {
		data := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{byte(i + 1)}, 32))
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := settings(name, p, root)
	if err != nil || !strings.Contains(cfg, `role = "exit"`) || !strings.Contains(cfg, `tunnel_connect = "192.0.2.1:1194"`) {
		t.Fatal("client config", err)
	}
	p.Role = "server"
	cfg, err = settings(name, p, root)
	if err != nil || !strings.Contains(cfg, `tunnel_listen = "192.0.2.1:1194"`) {
		t.Fatal("server config", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte("malformed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := settings(name, p, root); err == nil {
		t.Fatal("bad token")
	}
}
