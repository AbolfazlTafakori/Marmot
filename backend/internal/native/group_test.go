package native

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

func TestNativeLifecycle(t *testing.T) {
	const name = "marmot-awg@test"
	var live atomic.Int32
	r := func(ctx context.Context, s string, ready func()) error {
		if s != name {
			return errors.New("bad profile")
		}
		live.Add(1)
		defer live.Add(-1)
		ready()
		<-ctx.Done()
		return nil
	}
	for _, names := range [][]string{{name, name}, {"untrusted"}, {name, "marmot-awg@b"}} {
		if _, err := start(t.Context(), names, []string{name, "marmot-awg@b"}, func(string) (runner, error) { return r, nil }); err == nil || live.Load() != 0 {
			t.Fatal("startup rollback failed")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	g, err := start(ctx, []string{name}, []string{name}, func(string) (runner, error) { return r, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	cancel()
	for _, action := range []string{"status", "restart", "stop", "start", "start"} {
		if _, err := g.Action(t.Context(), action, name); err != nil {
			t.Fatal(err)
		}
		status, err := g.Action(t.Context(), "status", name)
		if err != nil || action == "stop" && (live.Load() != 0 || status != "inactive") || action != "stop" && (live.Load() != 1 || status != "active") {
			t.Fatalf("%s: %s %v", action, status, err)
		}
	}
	g.Close()
	if live.Load() != 0 {
		t.Fatal("leaked engine")
	}
	if _, err := g.Action(t.Context(), "start", name); err == nil {
		t.Fatal("started after close")
	}
}
