package update

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestQueue(t *testing.T) {
	root := t.TempDir()
	drop := filepath.Join(root, "incoming")
	if err := os.Mkdir(drop, 0o700); err != nil {
		t.Fatal(err)
	}
	// Linux publishes with RENAME_NOREPLACE; this is the same promise.
	publish := func(from, to string) error {
		if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
			return fs.ErrExist
		}
		return os.Rename(from, to)
	}
	idle := PanelResult{Generation: 4, State: "idle"}
	entries := func() []string {
		list, err := os.ReadDir(drop)
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, e := range list {
			names = append(names, e.Name())
		}
		return names
	}
	for name, tc := range map[string]struct {
		state        PanelResult
		action, boot string
	}{
		"no boot id":     {idle, "rollback", ""},
		"unpinned":       {idle, "install latest", "b"},
		"extra argument": {idle, "install v1.2.3 -force", "b"},
		"in flight":      {PanelResult{Generation: 4, State: "running"}, "rollback", "b"},
	} {
		if queue(root, tc.state, tc.action, tc.boot, publish) == nil || len(entries()) != 0 {
			t.Error(name, "accepted:", entries())
		}
	}
	if err := queue(root, idle, "install v1.2.3", "b", publish); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		raw, err := os.ReadFile(filepath.Join(drop, "request"))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if got := read(); got != "4 b install v1.2.3\n" || len(entries()) != 1 {
		t.Fatalf("request %q in %v", got, entries())
	}
	// A pending request is not replaced, and no temporary file stays.
	if err := queue(root, idle, "rollback", "b", publish); !errors.Is(err, fs.ErrExist) {
		t.Fatal("replaced a pending request:", err)
	}
	if got := read(); got != "4 b install v1.2.3\n" || len(entries()) != 1 {
		t.Fatalf("request %q in %v", got, entries())
	}
	if queue(filepath.Join(root, "absent"), idle, "rollback", "b", publish) == nil {
		t.Fatal("queued without a drop directory")
	}
	if Queue(root, idle, "reboot") == nil {
		t.Fatal("unknown action accepted")
	}
}
