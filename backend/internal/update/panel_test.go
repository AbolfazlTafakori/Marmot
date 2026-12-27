package update

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPanelQueue(t *testing.T) {
	dir := t.TempDir()
	drop := filepath.Join(dir, "incoming")
	if err := os.Mkdir(drop, 0700); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(drop, "request")
	s := PanelResult{Generation: 1, State: "idle"}
	if err := s.persist(dir); err != nil {
		t.Fatal(err)
	}
	calls := 0
	consume := func() error {
		return Consume(dir, "boot", "v1.0.0", func(a string) string { calls++; return "healthy" })
	}
	send := func(raw string) error {
		if err := os.WriteFile(f, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		return consume()
	}
	good := envelope(s, "install v2.0.0", "boot")
	for _, bad := range []string{good + "-force", envelope(s, "install v0.1.0", "boot"), envelope(s, "rollback", "boot"), envelope(s, "install v2.0.0", "old"), envelope(s, "install v2.0.0 -from /tmp", "boot"), string(make([]byte, 193))} {
		if send(bad) == nil || calls != 0 {
			t.Fatal("untrusted request")
		}
	}
	current, err := PanelState(dir)
	if err != nil || current.Generation != 7 || current.State != "rejected_file" {
		t.Fatal("durable rejections")
	}
	good = envelope(current, "install v2.0.0", "boot")
	if send(good) != nil || calls != 1 {
		t.Fatal("install")
	}
	if send(good) == nil || calls != 1 {
		t.Fatal("replay")
	}
	s, e := PanelState(dir)
	if e != nil || s.Generation != 9 || s.State != "rejected_expired" || s.Previous != "v1.0.0" {
		t.Fatal("durable generation")
	}
	if send(envelope(s, "rollback", "boot")) != nil || calls != 2 {
		t.Fatal("rollback")
	}
}
func TestPanelRequestSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	link := filepath.Join(dir, "request")
	if e := os.WriteFile(target, []byte("ignored"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(target, link); e != nil {
		t.Skip("symlink permission unavailable")
	}
	if _, e := readClaim(link); e == nil {
		t.Fatal("followed symlink")
	}
}
