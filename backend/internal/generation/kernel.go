package generation

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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

type sharedLink struct {
	profile serviceprofile.Profile
	group   *native.Group
	refs    int
}
type kernelPool struct {
	mu    sync.Mutex
	links map[string]*sharedLink
	start func(ctx context.Context, dir, name string, p serviceprofile.Profile) (*native.Group, error)
}

func (p *kernelPool) acquire(dir, units string) (func(), error) {
	var held []string
	release := func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, name := range held {
			link := p.links[name]
			link.refs--
			if link.refs == 0 {
				link.group.Close()
				delete(p.links, name)
			}
		}
	}
	for _, name := range strings.Fields(units) {
		if err := p.add(dir, name); err != nil {
			release()
			return nil, err
		}
		held = append(held, name)
	}
	return release, nil
}
func (p *kernelPool) add(dir, name string) error {
	if !serviceprofile.Name.MatchString(name) || serviceprofile.Owner(name) != serviceprofile.Kernel {
		return errUnavailable
	}
	raw, err := os.ReadFile(filepath.Join(dir, "fleet", name+".json"))
	if err != nil {
		return err
	}
	cfg, err := serviceprofile.Read(name, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if link := p.links[name]; link != nil {
		if link.profile != cfg {
			return errUnavailable
		}
		link.refs++
		return nil
	}
	group, err := p.start(context.Background(), dir, name, cfg)
	if err != nil {
		return err
	}
	p.links[name] = &sharedLink{cfg, group, 1}
	return nil
}
func (p *kernelPool) lookup(name string) *sharedLink {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.links[name]
}
func serveKernel(ctx context.Context, p *kernelPool) (func(), error) {
	l, e := listen(".kernel")
	if e != nil {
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
			if json.NewDecoder(io.LimitReader(c, 512)).Decode(&q) == nil {
				link := p.lookup(q.Name)
				if link == nil {
					_ = c.Close()
					continue
				}
				group := link.group
				action, cancel := context.WithTimeout(ctx, 15*time.Second)
				status, err := group.Action(action, q.Action, q.Name)
				cancel()
				_ = json.NewEncoder(c).Encode(kernelResult{status, err == nil})
			}
			_ = c.Close()
		}
	}()
	return func() { _ = l.Close(); <-done }, nil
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
