package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marmot/internal/crypto"
	"marmot/internal/store"
)

func TestBackupAndRestore(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	key, cfg, token := filepath.Join(dir, "identity.key"), filepath.Join(dir, "marmot.toml"), filepath.Join(dir, "bot.token")
	id, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := id.SaveIdentity(key); err != nil {
		t.Fatal(err)
	}
	q := filepath.ToSlash
	toml := "[node]\nid = \"n\"\nrole = \"exit\"\nidentity_key_file = \"" + q(key) + "\"\n[api]\ndata_dir = \"" + q(data) +
		"\"\n[alerts]\ntelegram_token_file = \"" + q(token) + "\"\ntelegram_chat_id = 1\n"
	for path, text := range map[string]string{cfg: toml, token: "secret-token"} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The database stays open, as it does beside a running node.
	st, err := store.Open(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateAdmin(context.Background(), &store.Admin{Username: "boss", PasswordHash: "x", Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MARMOT_BACKUP_PASSWORD", "a long enough password")
	file := filepath.Join(dir, "b.backup")
	if err := cmdBackup([]string{"-config", cfg, "-out", file}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(file)
	if bytes.Contains(raw, []byte("secret-token")) || bytes.Contains(raw, []byte("identity")) {
		t.Fatal("the backup is readable")
	}
	if err := cmdBackup([]string{"-config", cfg, "-out", file}, nil, io.Discard); err == nil {
		t.Fatal("a backup overwrote another")
	}

	// Existing files stay unless -force is given, and then as copies.
	if err := os.WriteFile(token, []byte("newer"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdRestore([]string{"-in", file}, nil, io.Discard); err == nil || !strings.Contains(err.Error(), "-force") {
		t.Fatalf("restore over existing files: %v", err)
	}
	if err := cmdRestore([]string{"-in", file, "-force"}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(token); string(got) != "secret-token" {
		t.Fatalf("token %q", got)
	}
	old, _ := filepath.Glob(token + ".before-restore-*")
	if len(old) != 1 {
		t.Fatalf("the replaced file was not kept: %v", old)
	}
	if got, _ := os.ReadFile(old[0]); string(got) != "newer" {
		t.Fatalf("kept %q", got)
	}
	st, err = store.Open(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AdminByUsername(context.Background(), "boss"); err != nil {
		t.Fatalf("administrator lost: %v", err)
	}
	_ = st.Close()

	root := filepath.Join(dir, "rehearsal")
	if err := cmdRestore([]string{"-in", file, "-root", root}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}

	// A flipped bit or another password opens nothing.
	raw[len(raw)-1] ^= 1
	bad := filepath.Join(dir, "bad.backup")
	if err := os.WriteFile(bad, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdRestore([]string{"-in", bad, "-list"}, nil, io.Discard); err == nil {
		t.Fatal("a damaged backup was accepted")
	}
	t.Setenv("MARMOT_BACKUP_PASSWORD", "another long password")
	if err := cmdRestore([]string{"-in", file, "-list"}, nil, io.Discard); err == nil {
		t.Fatal("a wrong password was accepted")
	}
}
