// Package native supervises explicitly opted-in, in-process link engines.
package native

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"marmot/internal/serviceprofile"
)

// Group routes actions to local instances without falling back to an
// external process if creation fails. Membership is fixed for its lifetime.
type Group struct {
	units map[string]*unit
	order []string
}

type runner func(context.Context, string, func()) error
type unit struct {
	mu     sync.Mutex
	run    runner
	cancel context.CancelFunc
	done   chan error
	closed bool
	failed bool
}

// Start opens all requested links before the node binds its listeners.
func Start(ctx context.Context, requested, registered string) (*Group, error) {
	return start(ctx, strings.Fields(requested), strings.Fields(registered), run)
}

func start(ctx context.Context, names, allowed []string, r runner) (*Group, error) {
	g := &Group{units: make(map[string]*unit), order: names}
	for _, name := range names {
		if len(names) > 64 || !serviceprofile.Name.MatchString(name) || !slices.Contains(allowed, name) || g.units[name] != nil {
			return nil, errors.New("invalid, duplicate or unregistered native unit")
		}
		g.units[name] = &unit{run: r}
	}
	for _, name := range names {
		if _, err := g.Action(ctx, "start", name); err != nil {
			g.Close()
			return nil, fmt.Errorf("open %s: %w", name, err)
		}
	}
	return g, nil
}

// Owns reports whether a profile is reserved by this process.
func (g *Group) Owns(name string) bool { return g.units[name] != nil }

func (u *unit) state() string {
	if u.done != nil {
		select {
		case <-u.done: //nolint:errcheck // Unexpected exits always mark the engine failed.
			u.cancel()
			u.done = nil
			u.failed = true
		default:
			return "active"
		}
	}
	if u.failed {
		return "failed"
	}
	return "inactive"
}

func (u *unit) stop() error {
	if u.done == nil {
		return nil
	}
	u.cancel()
	err := <-u.done
	u.done = nil
	if errors.Is(err, context.Canceled) {
		err = nil
	}
	u.failed = err != nil
	return err
}

// Action serializes lifecycle changes per instance. A completed HTTP
// request must not cancel the lifetime of a successfully started device.
func (g *Group) Action(ctx context.Context, action, name string) (string, error) {
	u := g.units[name]
	if u == nil {
		return "", errors.New("unknown native unit")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return "", errors.New("native supervisor closed")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	state := u.state()
	switch action {
	case "status":
		return state, nil
	case "stop":
		return "", u.stop()
	case "restart":
		if err := u.stop(); err != nil {
			return "", err
		}
	case "start":
		if state == "active" {
			return state, nil
		}
	default:
		return "", errors.New("unknown native action")
	}
	lifetime, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	done := make(chan error, 1)
	u.done, u.cancel = done, cancel
	u.failed = false
	go func() { done <- u.run(lifetime, name, func() { close(ready) }) }()
	timer := time.NewTimer(12 * time.Second)
	defer timer.Stop()
	select {
	case <-ready:
		return "active", nil
	case err := <-done:
		cancel()
		u.done = nil
		u.failed = true
		return "failed", errors.Join(errors.New("native engine exited before readiness"), err)
	case <-ctx.Done():
		return "", errors.Join(ctx.Err(), u.stop())
	case <-timer.C:
		return "", errors.Join(errors.New("native engine startup timeout"), u.stop())
	}
}

// Close tears down links in reverse order, including partial startup.
func (g *Group) Close() {
	for i := len(g.order) - 1; i >= 0; i-- {
		u := g.units[g.order[i]]
		u.mu.Lock()
		u.closed = true
		_ = u.stop()
		u.mu.Unlock()
	}
}
