//go:build linux

package generation

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marmot/internal/config"
)

// A subprocess speaks the private worker readiness protocol. It does not open
// a public listener or depend on a second real node for admission.
func TestPlaneWorkerProcess(t *testing.T) {
	if os.Getenv("MARMOT_GENERATION") != "worker" || os.Getenv("PLANE_TEST_EXE") == "" {
		return
	}
	if _, err := config.LoadFile("node.toml"); err != nil {
		t.Fatal(err)
	}
	l, err := listen(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	for {
		c, e := l.Accept()
		if e != nil {
			return
		}
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		var op [1]byte
		if _, e = io.ReadFull(c, op[:]); e == nil {
			switch op[0] {
			case 'a', 'p', 's', 'r', 'i':
				_, _ = c.Write([]byte{1})
			}
		}
		_ = c.Close()
	}
}

func TestPlaneStageAndRecover(t *testing.T) {
	base := t.TempDir()
	t.Chdir(base)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PLANE_TEST_EXE", exe)
	for _, bin := range []string{"marmot", "candidate-" + nextToken} {
		path := filepath.Join(base, bin)
		planeWrite(t, path, []byte("#!/bin/sh\nexec \"$PLANE_TEST_EXE\" -test.run=^TestPlaneWorkerProcess$\n"))
		if err = os.Chmod(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	planeWrite(t, "identity.key", []byte("fixture"))
	raw := planeConfig(t)
	cfg, err := config.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	routes, err := compileRoutes(cfg.Config)
	if err != nil {
		t.Fatal(err)
	}
	s := &supervisor{base: base, routes: routes, entry: true}
	s.active, err = s.launch(firstToken, "marmot", raw, nil, "stage")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		s.active.stop()
		s.other.stop()
		for _, w := range s.draining {
			w.stop()
		}
	}()
	q := request{Action: "stage", Token: nextToken, Config: append([]byte("# fleet-slot=1\n"), raw...)}
	if !s.change(q) || s.other == nil || s.change(q) {
		t.Fatal("stage or duplicate admission")
	}
	if !s.change(request{Action: "switch", Token: nextToken}) || s.active.token != nextToken || s.share != 0 {
		t.Fatal("cutover")
	}
	if !s.change(request{Action: "finish", Token: nextToken}) {
		t.Fatal("finish")
	}
	old := s.other
	if !reap(old) {
		t.Fatal("retired generation busy")
	}
	s.other = nil
	if _, e := os.Stat(old.dir); !os.IsNotExist(e) {
		t.Fatal("old plane not released")
	}
	if !s.change(request{Action: "recover", Token: firstToken, Config: raw}) || s.active.token != firstToken || !s.retired {
		t.Fatal("recovery")
	}
	for _, op := range []string{"members", "reshape"} {
		if _, e := s.launch(nextToken, "missing", raw, []byte("incomplete"), op); e == nil {
			t.Fatal("incomplete assets")
		}
	}
	if s.change(request{Action: "stage", Token: nextToken, Config: []byte("# fleet-slot=70000\n")}) {
		t.Fatal("slot overflow")
	}
	if s.change(request{Action: "stage", Token: nextToken, Config: []byte("# fleet-slot=2\n[")}) {
		t.Fatal("invalid configuration")
	}
}

func TestPlaneControlFiles(t *testing.T) {
	base := t.TempDir()
	t.Chdir(base)
	dir := "next-" + firstToken
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	raw := planeConfig(t)
	for _, dest := range []string{dir, "."} {
		planeWrite(t, filepath.Join(dest, "node.toml"), raw)
		planeWrite(t, filepath.Join(dest, "assets.tar"), []byte("assets"))
	}
	planeWrite(t, "candidate-"+firstToken, []byte("candidate"))
	planeWrite(t, "marmot", []byte("binary"))
	l, err := listen(control)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	inspected := make(chan bool, 1)
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			_ = c.SetDeadline(time.Now().Add(time.Second))
			var q request
			ok := json.NewDecoder(c).Decode(&q) == nil && string(q.Config) == string(raw) && string(q.Assets) == "assets" && q.Token == firstToken
			_, _ = c.Write([]byte{1})
			_ = c.Close()
			select {
			case inspected <- ok:
			case <-ctx.Done():
				return
			}
		}
	}()
	for _, op := range []string{"stage", "members", "reshape", "recover"} {
		if err = Command([]string{base, op, firstToken}); err != nil {
			t.Fatal(err)
		}
		select {
		case ok := <-inspected:
			if !ok {
				t.Fatal("incomplete request", op)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}
