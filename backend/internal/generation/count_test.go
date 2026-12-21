package generation

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkerCountFollowsMembership(t *testing.T) {
	dir := t.TempDir()
	l := ledger{countFile: filepath.Join(dir, "count")}
	check := func(want string) {
		raw, e := os.ReadFile(l.countFile)
		if e != nil || string(raw) != want {
			t.Fatal(e, string(raw))
		}
	}
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	l.add(a)
	check("1")
	l.add(b)
	check("2")
	l.fold(a)
	l.fold(a)
	check("1")
	l.fold(b)
	check("0")
}
