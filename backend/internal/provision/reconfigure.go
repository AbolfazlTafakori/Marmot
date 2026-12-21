package provision

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"slices"
)

// CanReplace pins management endpoints and roles for every retained ID.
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
	for _, old := range p.hosts() {
		for _, h := range next.hosts() {
			if old.ID == h.ID {
				if old.IP != h.IP || old.SSHPort != h.SSHPort || p.entry(old.ID) != next.entry(h.ID) {
					return false
				}
			} else if old.IP == h.IP {
				return false
			}
		}
	}
	return true
}

func (p Plan) entry(id string) bool {
	return slices.ContainsFunc(p.Entries, func(h Host) bool { return h.ID == id })
}
func (p Plan) has(id string) bool {
	return p.entry(id) || slices.ContainsFunc(p.Exits, func(h Host) bool { return h.ID == id })
}

// MembershipChanged reports whether the operation requires identity changes.
func (p Plan) MembershipChanged(next Plan) bool {
	if len(p.Entries)+len(p.Exits) != len(next.Entries)+len(next.Exits) {
		return true
	}
	for _, h := range next.hosts() {
		if !p.has(h.ID) {
			return true
		}
	}
	return false
}

// liveMembers compares the persisted form so omitted optional slices survive recovery.
func (p Plan) liveMembers(next Plan) bool {
	if !p.MembershipChanged(next) || p.width() != next.width() {
		return false
	}
	for _, old := range p.hosts() {
		for _, h := range next.hosts() {
			if old.ID == h.ID {
				a, _ := json.Marshal(old)
				b, _ := json.Marshal(h)
				if !bytes.Equal(a, b) {
					return false
				}
			}
		}
	}
	p.Entries, p.Exits = next.Entries, next.Exits
	a, _ := json.Marshal(p)
	b, _ := json.Marshal(next)
	return bytes.Equal(a, b)
}

// liveExtension requires the same worker topology and transport port layout.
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
	// A retained port cannot be reassigned to another service or protocol.
	type owner struct{ tunnel, id, protocol string }
	existing := map[uint16]owner{}
	for _, t := range p.allTunnels() {
		for _, svc := range t.Services {
			existing[svc.ListenPort] = owner{t.ID, svc.ID, svc.Protocol}
		}
	}
	for _, t := range next.allTunnels() {
		for _, svc := range t.Services {
			if old, ok := existing[svc.ListenPort]; ok && old != (owner{t.ID, svc.ID, svc.Protocol}) {
				return false
			}
		}
	}
	return true
}

// requiresCutover separates changes that must never receive canary traffic
// from additions and policy edits that can safely share a gradual ramp.
func (p Plan) requiresCutover(next Plan) bool {
	all := next.allTunnels()
	for _, t := range p.allTunnels() {
		i := slices.IndexFunc(all, func(n FleetTunnel) bool { return n.ID == t.ID })
		if i < 0 {
			return true
		}
		for _, svc := range t.Services {
			if !slices.Contains(all[i].Services, svc) {
				return true
			}
		}
	}
	return false
}

// Reconfigure prefers a live generation for compatible edits.
func (d Deployment) Reconfigure(ctx context.Context, next Plan, r CertificateRemote, j Journal) Result {
	return d.ReconfigureWithTraffic(ctx, next, r, j, "")
}

// ReconfigureWithTraffic refuses maintenance while any member reports flows.
func (d Deployment) ReconfigureWithTraffic(ctx context.Context, next Plan, r CertificateRemote, j Journal, busy string) Result {
	op := Operation{Before: d, Token: rand.Text(), Target: d.Digest, Next: &next}
	if !op.Valid("") || d.Plan.MembershipChanged(next) {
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
