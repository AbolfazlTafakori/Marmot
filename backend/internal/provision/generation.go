package provision

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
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
func generationSupport(ctx context.Context, g generationRemote, op *Operation) (bool, error) {
	live := 0
	op.used = new(big.Int)
	op.limit = op.Before.Plan.capacity()
	hosts := op.Before.Order()
	for _, h := range hosts {
		out, e := g.step(ctx, h, *op, "probe-gen", nil)
		if e != nil {
			return false, e
		}
		switch out {
		case "live":
			live++
			op.limit = min(op.limit, 2)
		case "classic":
		default:
			if raw, ok := strings.CutPrefix(out, "v2:"); ok {
				if len(raw) == 0 || len(raw) > 16384 || strings.Trim(raw, "0123456789abcdef") != "" {
					return false, errors.New("invalid slot bitmap")
				}
				bits, ok := new(big.Int).SetString(raw, 16)
				if !ok || bits.Sign() == 0 || bits.BitLen() > op.Before.Plan.capacity() && len(op.Before.Resources) == 0 {
					return false, errors.New("invalid slot range")
				}
				op.used.Or(op.used, bits)
				live++
				continue
			}
			op.limit = min(op.limit, 4)
			mask, e := strconv.ParseUint(strings.TrimPrefix(out, "live:"), 10, 4)
			if e != nil || !strings.HasPrefix(out, "live:") || mask == 0 {
				return false, errors.New("invalid generation probe")
			}
			op.used.Or(op.used, new(big.Int).SetUint64(mask))
			live++
		}
	}
	if live != 0 && live != len(hosts) {
		return false, errors.New("mixed fleet capabilities")
	}
	return live != 0, nil
}

// Check reserved ports before generating credentials or rendering bundles.
func (p Plan) available(slot int) bool {
	p.TransportPort += uint16(slot * p.width())
	return p.Validate("") == nil
}

func generationPayloads(d Deployment, alt bool) (map[string][]byte, error) {
	if alt {
		return payloadsAt(d, 1)
	}
	return payloadsAt(d, 0)
}
func payloadsAt(d Deployment, slot int) (map[string][]byte, error) {
	layouts, err := d.Plan.compileAllocated(slot, d.Resources[slot].Kernel)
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
		if slot != 0 {
			raw = append([]byte(fmt.Sprintf("# fleet-slot=%d\n", slot)), raw...)
		}
		bundle := files{"node.toml": raw}
		if len(l.files) > 0 {
			data, e := l.assets(d.Keys)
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
	if op.Next != nil {
		d.Plan = *op.Next
	}
	nodes := d.Order()
	result.Stage = "config"
	current := d.Slot
	if d.Alternate {
		current = 1
	}
	if current < 0 || current >= d.Plan.capacity() {
		return
	}
	if op.used == nil {
		op.used = new(big.Int)
		op.limit = min(2, d.Plan.capacity())
	}
	op.used.SetBit(op.used, current, 1)
	if op.Next != nil && len(d.Resources) == 0 {
		// New service ports cannot intersect any still-live generation.
		width := d.Plan.width()
		for _, t := range d.Plan.allTunnels() {
			for _, s := range t.Services {
				for _, port := range []uint16{s.ListenPort, s.TargetPort} {
					if port >= d.Plan.TransportPort && op.used.Bit(int(port-d.Plan.TransportPort)/width) != 0 {
						result.Stage = "drain"
						return
					}
				}
			}
		}
	}
	var payloads map[string][]byte
	var e error
	for slot := 0; slot < op.limit; slot++ {
		if op.used.Bit(slot) != 0 {
			continue
		}
		if !d.Plan.available(slot) || !op.planSlot(d.Plan, slot) {
			continue
		}
		d.Resources = op.Resources
		payloads, e = payloadsAt(d, slot)
		if e != nil {
			return
		}
		op.Slot = slot
		break
	}
	if payloads == nil {
		result.Stage = "drain"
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
	roll := generationRollout{op: op, deployment: d, retained: nodes, binary: binary, payloads: payloads}
	return roll.run(ctx, g, j, &touched)
}

// generationRollout shares the verification and commit barriers across upgrades,
// service changes and membership changes. Only retained hosts have two workers.
type generationRollout struct {
	op                Operation
	deployment        Deployment
	retained, retired []Host
	binary            []byte
	payloads          map[string][]byte
	startFresh        func() Result
}

func (roll generationRollout) run(ctx context.Context, g generationRemote, j Journal, touched *[]Host) (result Result) {
	op, d := roll.op, roll.deployment
	var e error
	result.Stage = "upgrade"
	for _, h := range roll.retained {
		result.Host = h.ID
		*touched = append(*touched, h)
		if _, e = g.step(ctx, h, op, "load-gen", roll.binary); e != nil {
			return
		}
		if _, e = g.step(ctx, h, op, "warm-gen", roll.payloads[h.ID]); e != nil {
			if errors.Is(e, errDrain) {
				result.Stage = "drain"
			}
			return
		}
	}
	if roll.startFresh != nil {
		if status := roll.startFresh(); status.Stage != "ready" {
			return status
		}
	}
	for _, action := range []string{"check-gen", "switch-gen"} {
		result.Stage = "verify"
		for _, h := range roll.retained {
			result.Host = h.ID
			if _, e = g.step(ctx, h, op, action, nil); e != nil {
				return
			}
		}
	}
	redirect, err := op.prepareHandoff(ctx, g)
	if err != nil {
		return
	}
	for _, h := range roll.retired {
		*touched = append(*touched, h)
		result.Host = h.ID
		var data []byte
		if op.Before.Plan.entry(h.ID) {
			data = redirect
		}
		if _, e = g.step(ctx, h, op, "pause-gen", data); e != nil {
			return
		}
	}
	all := d.Order()
	failed := make(chan string, len(all))
	var wg sync.WaitGroup
	for _, h := range all {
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
	for _, h := range roll.retained {
		wg.Go(func() { _, _ = g.step(finish, h, op, "finish-gen", nil) })
	}
	wg.Wait()
	return
}
