package provision

import (
	"context"
	"errors"
	"sync"
	"time"
)

type generationRemote interface {
	step(context.Context, Host, Operation, string, []byte) (string, error)
	Restore(context.Context, Host, Operation) error
}

func (s SSH) step(ctx context.Context, h Host, op Operation, action string, data []byte) (string, error) {
	return s.command(ctx, h, action, op.Token, data, op)
}
func generationSupport(ctx context.Context, g generationRemote, op Operation) (bool, error) {
	live := 0
	hosts := op.Before.Order()
	for _, h := range hosts {
		out, e := g.step(ctx, h, op, "probe-gen", nil)
		if e != nil {
			return false, e
		}
		switch out {
		case "live":
			live++
		case "classic":
		default:
			return false, errors.New("invalid generation probe")
		}
	}
	if live != 0 && live != len(hosts) {
		return false, errors.New("mixed fleet capabilities")
	}
	return live != 0, nil
}

func generationPayloads(d Deployment, alt bool) (map[string][]byte, error) {
	layouts, err := d.Plan.compileSlot(alt)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, h := range d.Order() {
		l := layouts[h.ID]
		raw, e := d.Plan.render(h, d.Keys, l)
		if e != nil {
			return nil, e
		}
		bundle := files{"node.toml": raw}
		if len(l.files) > 0 {
			data, e := l.assets()
			if e != nil {
				return nil, e
			}
			bundle["assets.tar"] = data
		}
		out[h.ID], err = bundle.archive()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Verify every new path before switching any public listener. The old
// generation remains available for rollback until the journal commits.
func switchGeneration(ctx context.Context, g generationRemote, j Journal, op Operation, binary []byte) (result Result) {
	op.Live = true
	d := op.Before
	nodes := d.Order()
	result.Stage = "config"
	payloads, e := generationPayloads(d, !d.Alternate)
	if e != nil {
		return
	}
	result.Stage = "preflight"
	if j.Begin(ctx, op) != nil {
		return
	}
	var touched []Host
	defer func() {
		if result.Stage != "ready" {
			result.Unconfirmed = undo(context.Background(), touched, func(c context.Context, h Host) error { return g.Restore(c, h, op) })
		}
	}()
	result.Stage = "upgrade"
	for _, h := range nodes {
		result.Host = h.ID
		touched = append(touched, h)
		if _, e = g.step(ctx, h, op, "load-gen", binary); e != nil {
			return
		}
		if _, e = g.step(ctx, h, op, "warm-gen", payloads[h.ID]); e != nil {
			if errors.Is(e, errDrain) {
				result.Stage = "drain"
			}
			return
		}
	}
	for _, action := range []string{"check-gen", "switch-gen"} {
		result.Stage = "verify"
		for _, h := range nodes {
			result.Host = h.ID
			if _, e = g.step(ctx, h, op, action, nil); e != nil {
				return
			}
		}
	}
	failed := make(chan string, len(nodes))
	var wg sync.WaitGroup
	for _, h := range nodes {
		wg.Go(func() {
			if j.Healthy(ctx, h, d) != nil {
				failed <- h.ID
			}
		})
	}
	wg.Wait()
	close(failed)
	if id, ok := <-failed; ok {
		result.Host = id
		return
	}
	result.Host = ""
	if j.Complete(ctx, op) != nil {
		return
	}
	result.Stage = "ready"
	// A lost cleanup acknowledgement is retried before the next staging.
	finish, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, h := range nodes {
		wg.Go(func() { _, _ = g.step(finish, h, op, "finish-gen", nil) })
	}
	wg.Wait()
	return
}
