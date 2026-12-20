package native

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestGenerationRollback(t *testing.T) {
	names := []string{"marmot-tun@a", "marmot-awg@b"}
	var started, active atomic.Int32
	good := func(ctx context.Context, _ string, ready func()) error {
		started.Add(1)
		if active.Add(1) > 1 {
			t.Error("overlapping engines")
		}
		defer active.Add(-1)
		ready()
		ready()
		<-ctx.Done()
		return ctx.Err()
	}
	bad := errors.New("bad replacement")
	var fail int
	build := func(name string) (runner, error) {
		if name == names[1] || fail == 1 {
			return nil, bad
		}
		if fail == 2 {
			return func(context.Context, string, func()) error { return bad }, nil
		}
		return good, nil
	}
	if _, err := start(t.Context(), names, names, build); !errors.Is(err, bad) || started.Load() != 0 {
		t.Fatal("preflight allocated resources")
	}
	g, err := start(t.Context(), names[:1], names, build)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	for i := 1; i <= 2; i++ {
		fail = i
		state, err := g.Action(t.Context(), "restart", names[0])
		if !errors.Is(err, bad) || state != "active" || active.Load() != 1 || int(started.Load()) != i {
			t.Fatalf("restart %d: %s %v", i, state, err)
		}
	}
}

func TestStopRetainsGenerationUntilExit(t *testing.T) {
	names := []string{"marmot-tun@a", "marmot-awg@b"}
	stalled := make(chan struct{})
	release := make(chan struct{})
	build := func(name string) (runner, error) {
		return func(ctx context.Context, _ string, ready func()) error {
			ready()
			<-ctx.Done()
			if name == names[0] {
				close(stalled)
				<-release
			}
			return nil
		}, nil
	}
	g, err := start(t.Context(), names, names, build)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := g.Action(ctx, "stop", names[0]); done <- err }()
	<-stalled
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if state, err := g.Action(t.Context(), "start", names[0]); err == nil || state != "deactivating" {
		t.Fatal("replaced a running instance")
	}
	if _, err := g.Action(t.Context(), "restart", names[1]); err != nil {
		t.Fatal(err)
	}
	close(release)
	ctx2, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	if _, err := g.Action(ctx2, "stop", names[0]); err != nil {
		t.Fatal(err)
	}
}
