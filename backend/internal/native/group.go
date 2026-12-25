// Package native supervises explicitly opted-in, in-process link engines.
package native

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"marmot/internal/serviceprofile"
)

const startupLimit = 12 * time.Second
const stopLimit = 3 * time.Second

// Group owns the registered units until Close. Each unit serializes its own
// transitions. A blocked device cannot hold the lock of another device.
type Group struct {
	units     map[string]*unit
	order     []string
	closed    atomic.Bool
	closeOnce sync.Once
}
type runner func(context.Context, string, func()) error
type factory func(string) (runner, error)
type unit struct {
	gate             chan struct{}
	prepare          factory
	current          runner
	cancel           context.CancelFunc
	done             chan error
	stopping, failed bool
}

// Start validates the entire batch before allocating its first device.
func Start(ctx context.Context, requested, registered string) (*Group, error) {
	return start(ctx, strings.Fields(requested), strings.Fields(registered), prepare)
}

// StartKernel owns a single validated, immutable supervisor profile. dir is
// the generation it came with.
func StartKernel(ctx context.Context, dir, name string, p serviceprofile.Profile) (*Group, error) {
	return start(ctx, []string{name}, []string{name}, func(unit string) (runner, error) { return kernelRunner(dir, unit, p) })
}

func start(ctx context.Context, names, allowed []string, build factory) (*Group, error) {
	if len(names) > 64 {
		return nil, errors.New("too many native units")
	}
	g := &Group{units: make(map[string]*unit), order: slices.Clone(names)}
	prepared := make([]runner, len(names))
	for i, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !serviceprofile.Name.MatchString(name) || !slices.Contains(allowed, name) || g.units[name] != nil {
			return nil, errors.New("invalid, duplicate or unregistered native unit")
		}
		r, err := build(name)
		if err != nil {
			return nil, fmt.Errorf("prepare %s: %w", name, err)
		}
		prepared[i] = r
		g.units[name] = &unit{gate: make(chan struct{}, 1), prepare: build}
	}
	for i, name := range names {
		if err := g.units[name].launch(ctx, name, prepared[i]); err != nil {
			g.Close()
			return nil, fmt.Errorf("open %s: %w", name, err)
		}
	}
	return g, nil
}

// Owns reports whether a profile is reserved by this process.
func (g *Group) Owns(name string) bool { return g.units[name] != nil }

func (u *unit) finished(err error) error {
	u.cancel()
	if u.stopping && errors.Is(err, context.Canceled) {
		err = nil
	}
	u.failed = !u.stopping || err != nil
	u.done, u.cancel, u.current = nil, nil, nil
	u.stopping = false
	return err
}
func (u *unit) state() string {
	if u.done != nil {
		select {
		case err := <-u.done:
			_ = u.finished(err)
		default:
			if u.stopping {
				return "deactivating"
			}
			return "active"
		}
	}
	if u.failed {
		return "failed"
	}
	return "inactive"
}

// A timed-out generation retains ownership until its runner really exits.
func (u *unit) stop(ctx context.Context) error {
	if u.done == nil {
		return nil
	}
	u.stopping = true
	u.cancel()
	timer := time.NewTimer(stopLimit)
	defer timer.Stop()
	select {
	case err := <-u.done:
		return u.finished(err)
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errors.New("native engine still stopping")
	}
}

func (u *unit) launch(ctx context.Context, name string, r runner) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	lifetime, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	done := make(chan error, 1)
	u.done, u.cancel, u.current, u.failed = done, cancel, r, false
	go func() { done <- r(lifetime, name, sync.OnceFunc(func() { close(ready) })) }()
	timer := time.NewTimer(startupLimit)
	defer timer.Stop()
	select {
	case <-ready:
		if ctx.Err() != nil {
			return errors.Join(ctx.Err(), u.stop(context.Background()))
		}
		if u.state() != "active" {
			return errors.New("native engine exited during startup")
		}
		return nil
	case err := <-done:
		return errors.Join(errors.New("native engine exited before readiness"), u.finished(err))
	case <-ctx.Done():
		return errors.Join(ctx.Err(), u.stop(context.Background()))
	case <-timer.C:
		return errors.Join(errors.New("native engine startup timeout"), u.stop(context.Background()))
	}
}

// Action prepares a replacement before stopping the previous generation.
// The HTTP request controls startup only, never the running device.
func (g *Group) Action(ctx context.Context, action, name string) (string, error) {
	u := g.units[name]
	if u == nil {
		return "", errors.New("unknown native unit")
	}
	select {
	case u.gate <- struct{}{}:
		defer func() { <-u.gate }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if g.closed.Load() {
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
		return "", u.stop(ctx)
	case "start":
		if state == "active" {
			return state, nil
		}
	case "restart":
	default:
		return "", errors.New("unknown native action")
	}
	if u.stopping {
		return state, errors.New("previous native engine still stopping")
	}
	next, err := u.prepare(name)
	if err != nil {
		return state, err
	}
	if err := ctx.Err(); err != nil {
		return state, err
	}
	previous := u.current
	if err := u.stop(ctx); err != nil {
		return u.state(), err
	}
	if err := u.launch(ctx, name, next); err != nil {
		if previous != nil && u.done == nil && !g.closed.Load() {
			restore := u.launch(context.Background(), name, previous)
			if restore != nil {
				err = errors.Join(err, fmt.Errorf("restore previous engine: %w", restore))
			}
		}
		return u.state(), err
	}
	return "active", nil
}

// Close tears down links in reverse order, including partial startup.
func (g *Group) Close() {
	g.closeOnce.Do(func() {
		g.closed.Store(true)
		for i := len(g.order) - 1; i >= 0; i-- {
			u := g.units[g.order[i]]
			u.gate <- struct{}{}
			_ = u.stop(context.Background())
			<-u.gate
		}
	})
}
