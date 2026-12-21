package provision

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"slices"
)

// CanReplace pins management identities and roles while allowing new data
// paths, priority, transports, tunnels and services on the existing hosts.
func (p Plan) CanReplace(next Plan, self string) bool {
	if p.ID != next.ID || next.Validate(self) != nil {
		return false
	}
	// Compare the persisted form. Empty optional slices become nil after
	// journal recovery and must never create a transaction on their own.
	current, _ := json.Marshal(p)
	proposed, _ := json.Marshal(next)
	if bytes.Equal(current, proposed) {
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

// liveExtension keeps the deployment's transport port layout, credentials
// and worker topology stable. Changing existing sockets requires maintenance.
func (p Plan) liveExtension(next Plan) bool {
	if p.TransportPort != next.TransportPort || p.Mode != next.Mode || !slices.Equal(p.ExtraModes, next.ExtraModes) {
		return false
	}
	for _, pair := range [][2][]Host{{p.Entries, next.Entries}, {p.Exits, next.Exits}} {
		a, b := pair[0], pair[1]
		if len(a) != len(b) {
			return false
		}
		for i, h := range a {
			other := b[i]
			if h.ID != other.ID || !slices.Equal(h.DataIPs, other.DataIPs) || !slices.Equal(h.Modes, other.Modes) {
				return false
			}
		}
	}
	all := next.allTunnels()
	for _, t := range p.allTunnels() {
		i := slices.IndexFunc(all, func(n FleetTunnel) bool { return n.ID == t.ID })
		if i < 0 {
			return false
		}
		for _, s := range t.Services {
			if !slices.Contains(all[i].Services, s) {
				return false
			}
		}
	}
	return true
}

// Reconfigure prefers a live generation for additive and policy-only edits.
func (d Deployment) Reconfigure(ctx context.Context, next Plan, r CertificateRemote, j Journal) Result {
	return d.ReconfigureWithTraffic(ctx, next, r, j, "")
}

// ReconfigureWithTraffic refuses maintenance while any member reports flows.
func (d Deployment) ReconfigureWithTraffic(ctx context.Context, next Plan, r CertificateRemote, j Journal, busy string) Result {
	op := Operation{Before: d, Token: rand.Text(), Target: d.Digest, Next: &next}
	if !op.Valid("") {
		return Result{Stage: "config"}
	}
	if g, ok := r.(generationRemote); ok && d.Plan.liveExtension(next) {
		live, err := generationSupport(ctx, g, &op)
		if err != nil {
			return Result{Stage: "preflight"}
		}
		if live {
			return switchGeneration(ctx, g, j, op, nil)
		}
	}
	if busy != "" {
		return Result{Stage: "drain", Host: busy}
	}
	d.Plan = next
	d.Slot, d.Alternate = 0, false
	return d.replaceConfig(ctx, r, j, op)
}
