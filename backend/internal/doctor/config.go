package doctor

import (
	"fmt"
	"net/netip"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/mesh"
	"marmot/internal/transport"
)

// TargetsFromConfig expands all dialed endpoints of c into probe targets,
// optionally filtered by peer ID and transport name.
func TargetsFromConfig(c *config.Config, peerFilter, trFilter string) ([]Target, []string, error) {
	locals := mesh.Locals{V4: parseIPs(c.Local.IPv4Pool), V6: parseIPs(c.Local.IPv6Pool)}
	var targets []Target
	var skippedAll []string
	seenSkipped := map[string]bool{}

	for i := range c.Peers {
		p := &c.Peers[i]
		if peerFilter != "" && p.ID != peerFilter {
			continue
		}
		if config.IsPendingPublicKey(p.PublicKey) {
			continue
		}
		pub, err := config.ParsePublicKey(p.PublicKey)
		if err != nil {
			return nil, nil, fmt.Errorf("peer %s: %w", p.ID, err)
		}
		spec := mesh.PeerSpec{Addrs: append(parseIPs(p.IPv4Pool), parseIPs(p.IPv6Pool)...)}
		for j := range p.Endpoints {
			e := &p.Endpoints[j]
			if !e.Dialed() || (trFilter != "" && e.Transport != trFilter) {
				continue
			}
			spec.Endpoints = append(spec.Endpoints, mesh.Endpoint{
				Transport: e.Transport,
				Ports:     e.Ports,
				PortRange: [2]uint16{e.PortRange.Lo, e.PortRange.Hi},
				Hop:       e.HopInterval.D(),
				Family:    mesh.ParseFamily(e.Family),
				Options:   e.Options,
			})
		}
		cands, skipped := mesh.Expand(spec, locals, func(name string) bool {
			_, err := transport.Get(name)
			return err == nil
		})
		for _, s := range skipped {
			if !seenSkipped[s] {
				seenSkipped[s] = true
				skippedAll = append(skippedAll, s)
			}
		}
		if len(cands) > 0 {
			targets = append(targets, Target{
				Peer:       core.NodeID(p.ID),
				PeerKey:    pub,
				Candidates: cands,
			})
		}
	}
	return targets, skippedAll, nil
}

func parseIPs(ss []string) []netip.Addr {
	out := make([]netip.Addr, 0, len(ss))
	for _, s := range ss {
		if a, err := netip.ParseAddr(s); err == nil {
			out = append(out, a.Unmap())
		}
	}
	return out
}
