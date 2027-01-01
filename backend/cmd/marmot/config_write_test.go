package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marmot/internal/crypto"
)

// workingNode writes an identity and a configuration that loads, with a
// comment that any rewrite would drop.
func workingNode(t *testing.T, id string) (dir, cfg, key string) {
	t.Helper()
	dir = t.TempDir()
	cfg, key = filepath.Join(dir, "marmot.toml"), filepath.Join(dir, "identity.key")
	identity, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := identity.SaveIdentity(key); err != nil {
		t.Fatal(err)
	}
	text := "# tuned by hand\n[node]\nid = \"" + id + "\"\nidentity_key_file = \"" + filepath.ToSlash(key) + "\"\n[api]\ndata_dir = \"" + filepath.ToSlash(dir) + "\"\n"
	if err := os.WriteFile(cfg, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, cfg, key
}

// unchanged fails unless path still holds want and nothing was left beside it.
func unchanged(t *testing.T, path, want string) {
	t.Helper()
	if got := mustRead(t, path); got != want {
		t.Fatalf("the configuration was overwritten:\n%s", got)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != filepath.Base(path) && e.Name() != "identity.key" {
			t.Error("left behind:", e.Name())
		}
	}
}

func TestSetupKeepsTheConfigurationOnAWrongAnswer(t *testing.T) {
	_, cfg, key := workingNode(t, "iran-01")
	before := mustRead(t, cfg)
	for name, answers := range map[string]string{
		"role":    "iran-01\nbogus\n7443\n443\nmask\n\n",
		"node id": "Not An ID\nrelay\n7443\n443\nmask\n\n",
		"port":    "iran-01\nrelay\nseven\n443\nmask\n\n",
		"peer":    "iran-01\nrelay\n7443\n443\nmask\nabroad-01\nnot-a-key\n192.0.2.1\n",
	} {
		err := cmdSetup([]string{"-config", cfg, "-key", key}, strings.NewReader(answers), io.Discard)
		if err == nil {
			t.Fatal(name, "accepted")
		}
		unchanged(t, cfg, before)
	}
}

func TestLinkApplyKeepsAConfigurationItCannotRead(t *testing.T) {
	_, initiator, _ := workingNode(t, "iran-01")
	var out bytes.Buffer
	if err := cmdLinkCreate([]string{"-config", initiator, "-name", "kharej-01", "-host", "192.0.2.1"}, &out); err != nil {
		t.Fatal(err)
	}
	_, uri, ok := strings.Cut(out.String(), "'")
	uri, _, _ = strings.Cut(uri, "'")
	if !ok {
		t.Fatal(out.String())
	}
	// One mistyped key: the node's peers and tunnels are still all in there.
	_, cfg, key := workingNode(t, "kharej-01")
	broken := mustRead(t, cfg) + "[telemetry]\nlog_levelx = \"debug\"\n"
	if err := os.WriteFile(cfg, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdLinkApply([]string{"-config", cfg, "-key", key, uri}, io.Discard); err == nil || !strings.Contains(err.Error(), "log_levelx") {
		t.Fatal("applied over a file it could not read:", err)
	}
	unchanged(t, cfg, broken)
}

// A restore that fails part way must not leave old and new files mixed.
func TestRestoreReplacesAllFilesOrNone(t *testing.T) {
	_, cfg, key := workingNode(t, "iran-01")
	t.Setenv("MARMOT_BACKUP_PASSWORD", "a long enough password")
	file := filepath.Join(t.TempDir(), "b.backup")
	if err := cmdBackup([]string{"-config", cfg, "-out", file}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	newer := mustRead(t, cfg) + "# newer\n"
	if err := os.WriteFile(cfg, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	// The second file cannot be written: its temporary name is taken.
	if err := os.MkdirAll(filepath.Join(key+".restoring", "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := cmdRestore([]string{"-in", file, "-force"}, nil, io.Discard); err == nil {
		t.Fatal("restore succeeded")
	}
	if got := mustRead(t, cfg); got != newer {
		t.Fatal("the configuration was replaced although the restore failed")
	}
	if left, _ := filepath.Glob(cfg + ".*"); len(left) != 0 {
		t.Error("left behind:", left)
	}
}
