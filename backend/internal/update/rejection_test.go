package update

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRejectedDirectories(t *testing.T) {
	dir := t.TempDir()
	req := filepath.Join(dir, "incoming", "request")
	s := PanelResult{Generation: 1, State: "idle"}
	if err := s.persist(dir); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		if err := os.MkdirAll(req, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(req, "nested"), []byte("discard"), 0600); err != nil {
			t.Fatal(err)
		}
		if Consume(dir, "boot", "v1.0.0", func(string) string { t.Fatal("applied bad input"); return "" }) == nil {
			t.Fatal("directory accepted")
		}
		if _, err := os.Lstat(filepath.Join(dir, "claimed")); !errors.Is(err, os.ErrNotExist) {
			t.Error("claim stuck")
		}
		next, e := PanelState(dir)
		if e != nil || next.State != "rejected_file" || next.Generation != s.Generation+1 {
			t.Fatal("missing rejection", e)
		}
		s = next
	}
	if err := os.WriteFile(req, []byte(envelope(s, "install v2.0.0", "boot")), 0600); err != nil {
		t.Fatal(err)
	}
	if queued, late := Pending(dir, time.Now().Add(2*time.Minute)); !queued || !late {
		t.Fatal("no timeout")
	}
	if err := Consume(dir, "boot", "v1.0.0", func(string) string { return "healthy" }); err != nil {
		t.Fatal("queue blocked", err)
	}
}
