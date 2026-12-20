package provision

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"time"
)

// UsesCertificates covers the explicit fleet trust bundles. Transports with
// ephemeral self-signed certificates manage those in their own listeners.
func (p Plan) UsesCertificates() bool {
	switch p.Mode {
	case "https", "http2", "masque", "tun", "direct-tls", "direct-masque", "openvpn-tcp", "openvpn-udp", "vision", "xhttp":
		return true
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
	result.Stage = "expiry"
	op := Operation{Before: d, Token: rand.Text(), Target: d.Digest, Renew: true}
	if !op.Valid("") {
		return
	}
	hosts := d.Order()
	due := false
	for _, h := range d.Plan.Exits {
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
	result.Stage = "config"
	layouts, err := d.Plan.compile()
	if err != nil {
		return
	}
	payloads := map[string][]byte{}
	for _, h := range hosts {
		result.Host = h.ID
		l := layouts[h.ID]
		raw, err := d.Plan.render(h, d.Keys, l)
		if err != nil {
			return
		}
		bundle := files{"node.toml": raw}
		if len(l.files) > 0 {
			data, e := l.assets()
			if e != nil {
				return
			}
			bundle["assets.tar"] = data
		}
		payloads[h.ID], err = bundle.archive()
		if err != nil {
			return
		}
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
	for _, step := range []string{"activate", "verify"} {
		result.Stage = step
		failed := make(chan string, len(hosts))
		var wg sync.WaitGroup
		for _, h := range hosts {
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
