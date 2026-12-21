package provision

import (
	"context"
	"crypto/rand"
	"errors"
	"reflect"
	"slices"
	"sync"
	"time"
)

// UsesCertificates covers the explicit fleet trust bundles. Transports with
// ephemeral self-signed certificates manage those in their own listeners.
func (p Plan) UsesCertificates() bool {
	return p.certificateExit(Host{})
}

func (p Plan) certificateExit(h Host) bool {
	for _, mode := range p.methods() {
		if !h.allows(mode) {
			continue
		}
		switch mode {
		case "https", "http2", "masque", "tun", "direct-tls", "direct-masque", "openvpn-tcp", "openvpn-udp", "vision", "xhttp":
			return true
		}
	}
	return false
}

// CertificateRemote stages an entire new trust generation before any switch.
type CertificateRemote interface {
	Due(context.Context, Host, Operation) (bool, error)
	Stage(context.Context, Host, Operation, []byte) error
	Activate(context.Context, Host, Operation) error
	Restore(context.Context, Host, Operation) error
}

// Due checks the remote PEM files against the renewal window.
func (s SSH) Due(ctx context.Context, h Host, op Operation) (bool, error) {
	out, err := s.command(ctx, h, "expiry", op.Token, nil, op)
	if err == nil && out != "due" && out != "valid" {
		err = errors.New("invalid expiry response")
	}
	return out == "due", err
}

// Stage validates and stores the complete replacement without restarting.
func (s SSH) Stage(ctx context.Context, h Host, op Operation, b []byte) error {
	_, err := s.command(ctx, h, "stage-cert", op.Token, b, op)
	return err
}

// Activate switches a previously staged trust generation.
func (s SSH) Activate(ctx context.Context, h Host, op Operation) error {
	_, err := s.command(ctx, h, "activate-cert", op.Token, nil, op)
	return err
}

// Renew rotates both ends together, preserving node identity and the deployed
// binary. A single stale peer prevents committing the new generation.
func (d Deployment) Renew(ctx context.Context, r CertificateRemote, j Journal) (result Result) {
	return d.RenewWithTraffic(ctx, r, j, false)
}

// RenewWithTraffic still checks expiration while busy. Only a group whose
// every member has the live supervisor may rotate a busy data plane.
func (d Deployment) RenewWithTraffic(ctx context.Context, r CertificateRemote, j Journal, busy bool) (result Result) {
	result.Stage = "expiry"
	op := Operation{Before: d, Token: rand.Text(), Target: d.Digest, Renew: true}
	if !op.Valid("") {
		return
	}
	due := false
	for _, h := range d.Plan.Exits {
		if !d.Plan.certificateExit(h) {
			continue
		}
		result.Host = h.ID
		needed, err := r.Due(ctx, h, op)
		if err != nil {
			return
		}
		due = due || needed
	}
	if !due {
		return Result{Stage: "current"}
	}
	if g, ok := r.(generationRemote); ok {
		result.Stage = "preflight"
		live, err := generationSupport(ctx, g, &op)
		if err != nil {
			return
		}
		if live {
			return switchGeneration(ctx, g, j, op, nil)
		}
	}
	if busy {
		return Result{Stage: "drain"}
	}
	return d.replaceConfig(ctx, r, j, op)
}

// CanReplace pins management identities and roles while allowing new data
// paths, priority, transports, tunnels and services on the existing hosts.
func (p Plan) CanReplace(next Plan, self string) bool {
	if p.ID != next.ID || next.Validate(self) != nil || reflect.DeepEqual(p, next) {
		return false
	}
	same := func(a, b []Host) bool {
		if len(a) != len(b) {
			return false
		}
		for _, h := range a {
			if !slices.ContainsFunc(b, func(n Host) bool { return n.ID == h.ID && n.IP == h.IP && n.SSHPort == h.SSHPort }) {
				return false
			}
		}
		return true
	}
	return same(p.Entries, next.Entries) && same(p.Exits, next.Exits)
}

// Reconfigure stages all members before an idle maintenance restart.
func (d Deployment) Reconfigure(ctx context.Context, next Plan, r CertificateRemote, j Journal) Result {
	op := Operation{Before: d, Token: rand.Text(), Target: d.Digest, Next: &next}
	if !op.Valid("") {
		return Result{Stage: "config"}
	}
	d.Plan = next
	d.Slot, d.Alternate = 0, false
	return d.replaceConfig(ctx, r, j, op)
}

func (d Deployment) replaceConfig(ctx context.Context, r CertificateRemote, j Journal, op Operation) (result Result) {
	hosts := d.Order()
	result.Stage = "config"
	payloads, err := generationPayloads(d, false)
	if err != nil {
		return
	}
	result.Stage = "stage"
	if j.Begin(ctx, op) != nil {
		return
	}
	var touched []Host
	defer func() {
		if result.Stage != "ready" {
			result.Unconfirmed = undo(context.Background(), touched, func(c context.Context, h Host) error { return r.Restore(c, h, op) })
		}
	}()
	for _, h := range hosts {
		result.Host = h.ID
		touched = append(touched, h)
		if r.Stage(ctx, h, op, payloads[h.ID]) != nil {
			return
		}
	}
	// No endpoint can be verified against peers still using the old root.
	// Launch all replacements before waiting for any signed status.
	waves := [][]Host{hosts}
	if op.Next != nil {
		// Bring listeners up before dialing. Simultaneous cold starts can
		// demote every transport when all addresses refuse the first attempt.
		waves = [][]Host{d.Plan.Exits, d.Plan.Entries}
	}
	for i, batch := range append(waves, hosts) {
		result.Stage = "activate"
		if i == len(waves) {
			result.Stage = "verify"
		}
		step := result.Stage
		failed := make(chan string, len(batch))
		var wg sync.WaitGroup
		for _, h := range batch {
			wg.Go(func() {
				var err error
				if step == "activate" {
					err = r.Activate(ctx, h, op)
				} else {
					err = j.Healthy(ctx, h, d)
				}
				if err != nil {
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
	}
	result.Host = ""
	if j.Complete(ctx, op) != nil {
		return
	}
	return Result{Stage: "ready"}
}

const renewalWindow = 30 * 24 * time.Hour
