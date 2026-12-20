package generation

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"time"

	"marmot/internal/native"
	"marmot/internal/serviceprofile"
)

// Linux identifies unkeyed tunnels by the underlay endpoints. Keep exactly
// one owner for those links and bind each worker to its own inner port.
func splitUnits(units string) (shared, private string) {
	var a, b []string
	for _, u := range strings.Fields(units) {
		if serviceprofile.Owner(u) == serviceprofile.Kernel {
			a = append(a, u)
		} else {
			b = append(b, u)
		}
	}
	return strings.Join(a, " "), strings.Join(b, " ")
}

type kernelCommand struct{ Action, Name string }
type kernelResult struct {
	Status string
	OK     bool
}

func serveKernel(ctx context.Context, shared string) (func(), error) {
	if shared == "" {
		return func() {}, nil
	}
	group, e := native.Start(ctx, shared, os.Getenv("MARMOT_MANAGED_UNITS"))
	if e != nil {
		return nil, e
	}
	l, e := listen(".kernel")
	if e != nil {
		group.Close()
		return nil, e
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.SetDeadline(time.Now().Add(20 * time.Second))
			var q kernelCommand
			if json.NewDecoder(io.LimitReader(c, 512)).Decode(&q) == nil && group.Owns(q.Name) {
				action, cancel := context.WithTimeout(ctx, 15*time.Second)
				status, err := group.Action(action, q.Action, q.Name)
				cancel()
				_ = json.NewEncoder(c).Encode(kernelResult{status, err == nil})
			}
			_ = c.Close()
		}
	}()
	return func() { _ = l.Close(); <-done; group.Close() }, nil
}

// Links routes panel actions for shared interfaces to their owner.
type Links struct {
	*native.Group
	Shared string
}

// Owns reports whether a worker or its supervisor manages the unit.
func (l Links) Owns(name string) bool {
	return l.Group.Owns(name) || slices.Contains(strings.Fields(l.Shared), name)
}

// Action dispatches a unit operation to the process that owns it.
func (l Links) Action(ctx context.Context, action, name string) (string, error) {
	if l.Group.Owns(name) {
		return l.Group.Action(ctx, action, name)
	}
	if !l.Owns(name) {
		return "", errUnavailable
	}
	c, e := (&net.Dialer{}).DialContext(ctx, "unix", "../.kernel")
	if e != nil {
		return "", e
	}
	defer func() { _ = c.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	if e := json.NewEncoder(c).Encode(kernelCommand{action, name}); e != nil {
		return "", e
	}
	var r kernelResult
	if json.NewDecoder(io.LimitReader(c, 512)).Decode(&r) != nil || !r.OK {
		return "", errUnavailable
	}
	return r.Status, nil
}
