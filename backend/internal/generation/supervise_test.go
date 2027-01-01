package generation

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/frame"
	"marmot/internal/node"
)

// planeProcessEnv marks the copies of the test binary that launch starts as
// data planes.
const planeProcessEnv = "PLANE_TEST_PROCESS"

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "run" && os.Getenv(planeProcessEnv) == "1" {
		planeProcess()
		return
	}
	os.Exit(m.Run())
}

// planeProcess is a data plane reduced to the private protocol: it
// acknowledges every command, echoes every stream and reports empty counters.
// It exits once they are collected, which the supervisor does just before it
// stops a plane (Windows cannot interrupt a process).
func planeProcess() {
	plane, err := listen(endpoint)
	if err != nil {
		os.Exit(2)
	}
	meter, err := publishOnce(".meter")
	if err != nil {
		os.Exit(2)
	}
	go func() {
		<-meter
		os.Exit(0)
	}()
	for {
		c, err := plane.Accept()
		if err != nil {
			os.Exit(0)
		}
		go func() {
			defer func() { _ = c.Close() }()
			var op [1]byte
			if _, err := io.ReadFull(c, op[:]); err != nil {
				return
			}
			if op[0] != 'o' {
				_, _ = c.Write([]byte{1})
				return
			}
			if _, err := frame.ReadStreamHeader(c); err != nil {
				return
			}
			_, _ = c.Write([]byte{1})
			_, _ = io.Copy(c, c)
		}()
	}
}

func publishOnce(path string) (<-chan struct{}, error) {
	l, err := listen(path)
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		c, err := l.Accept()
		if err == nil {
			_ = writeSnapshot(c, node.Status{})
			_ = c.Close()
		}
		close(done)
	}()
	return done, nil
}

// installPlanes copies the test binary under the names launch runs.
func installPlanes(t *testing.T, base string, names ...string) {
	t.Helper()
	t.Setenv(planeProcessEnv, "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	image, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		path := filepath.Join(base, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(path) })
		_, err = f.Write(image)
		if closeErr := f.Close(); err != nil || closeErr != nil {
			t.Fatal(err, closeErr)
		}
	}
}

// TestSuperviseReplacesThePlaneUnderALiveListener drives the supervisor the
// way the installer does: stage, check, switch, finish. The user port stays
// bound and carries new connections before and after.
func TestSuperviseReplacesThePlaneUnderALiveListener(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Dir(exe) // Supervise looks next to its own binary.
	// A short directory: unix socket paths have little room.
	work, err := os.MkdirTemp("", "sup")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(work) })
	t.Chdir(work)
	installPlanes(t, base, "marmot", "candidate-"+nextToken)
	current := filepath.Join(base, "current")
	planeWrite(t, current, []byte(firstToken))
	t.Cleanup(func() { _ = os.Remove(current) })

	raw := planeConfig(t)
	cfg, err := config.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	routes, err := compileRoutes(cfg.Config)
	if err != nil {
		t.Fatal(err)
	}
	planeWrite(t, "identity.key", []byte("fixture"))
	planeWrite(t, "node.toml", raw)
	next := "next-" + nextToken
	if err = os.Mkdir(next, 0o700); err != nil {
		t.Fatal(err)
	}
	planeWrite(t, filepath.Join(next, "node.toml"), append([]byte("# fleet-slot=1\n"), raw...))
	planeWrite(t, "candidate-"+nextToken, []byte("present"))

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- Supervise(ctx, cfg.Config, func(c context.Context, _ func() node.Status) { <-c.Done() })
	}()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error("supervise", err)
			}
		case <-time.After(40 * time.Second):
			t.Error("supervisor did not stop")
		}
	}()

	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	run := func(action, token string) error { return Command([]string{here, action, token}) }
	deadline := time.Now().Add(30 * time.Second)
	for err = run("supports-layout", firstToken); err != nil; err = run("supports-layout", firstToken) {
		select {
		case err := <-done:
			done <- err
			t.Fatal("supervisor ended early", err)
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("supervisor never answered", err)
		}
	}

	user := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(routes.rules[0].Port)))
	echo := func() {
		t.Helper()
		c, err := net.DialTimeout("tcp", user, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err = c.Write([]byte("ping")); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, 4)
		if _, err = io.ReadFull(c, got); err != nil || string(got) != "ping" {
			t.Fatal(string(got), err)
		}
	}
	echo()
	for _, step := range []struct{ action, token string }{
		{"stage", nextToken}, {"check", nextToken}, {"switch", nextToken}, {"finish", nextToken},
	} {
		if err := run(step.action, step.token); err != nil {
			t.Fatal(step.action, err)
		}
		echo()
	}
	if run("switch", "cccccccccccccccccccccccc") == nil {
		t.Fatal("switched to a plane that was never staged")
	}
	for _, action := range []string{"slots", "inventory"} {
		if err := run(action, nextToken); err != nil {
			t.Fatal(action, err)
		}
	}
}
