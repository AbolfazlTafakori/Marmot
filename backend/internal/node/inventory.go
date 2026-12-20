package node

import (
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/session"
)

// sessionRef is one live session entry from the node's single authoritative
// inventory, carrying explicit ownership metadata (tunnel scope, generation,
// direction, and owning link for outbound sessions).
type sessionRef struct {
	s           session.PeerSession
	link        *peerLink
	tunnelID    core.NodeID
	owner       *tunnelRuntime
	gen         uint64
	outbound    bool
	laneCeiling int
}

type inventoryKey struct {
	id       crypto.SessionID
	outbound bool
}

// liveSessionInventoryLocked collects every live session owned by the node
// across legacy peer links, active tunnel runtimes, and the inbound acceptor,
// deduplicated by (SessionID, outbound) so no session is ever double-counted.
// Caller must hold n.mu.RLock (or Lock).
func (n *Node) liveSessionInventoryLocked() []sessionRef {
	if !n.running {
		return nil
	}
	seen := make(map[inventoryKey]struct{})
	out := make([]sessionRef, 0, len(n.links)+len(n.tunnels))

	add := func(ref sessionRef) {
		if ref.s == nil || !live(ref.s) {
			return
		}
		if ref.tunnelID != "" {
			tr := n.tunnels[ref.tunnelID]
			if tr == nil || !tr.enabled || !tr.allowedMembers[ref.s.Peer()] {
				return
			}
			ref.owner, ref.gen = tr, tr.gen
			policy := tr.cfg.PolicyFor(string(ref.s.Peer()))
			if policy.AdaptiveLanes {
				ref.laneCeiling = policy.TargetActiveLanes
			}
		}
		k := inventoryKey{id: ref.s.ID(), outbound: ref.outbound}
		if _, dup := seen[k]; dup {
			return
		}
		seen[k] = struct{}{}
		out = append(out, ref)
	}

	for _, l := range n.links {
		if s := l.session(); s != nil {
			add(sessionRef{s: s, link: l, tunnelID: s.TunnelID(), outbound: true})
		}
	}
	for _, tr := range n.tunnels {
		if !tr.enabled {
			continue
		}
		for _, l := range tr.links {
			if s := l.session(); s != nil {
				add(sessionRef{s: s, link: l, tunnelID: tr.id, gen: tr.gen, outbound: true})
			}
		}
	}
	if n.acceptor != nil {
		for _, s := range n.acceptor.Sessions() {
			add(sessionRef{s: s, tunnelID: s.TunnelID(), outbound: false})
		}
	}
	return out
}
