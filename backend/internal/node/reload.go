package node

import (
	"errors"
	"net/netip"
	"reflect"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/mesh"
	"marmot/internal/serviceprofile"
	"marmot/internal/transport"
	_ "marmot/internal/transport/managed"
)

// Reload applies a new validated configuration without a restart:
//   - removed or re-keyed peers lose their sessions at once (revocation);
//   - unchanged peers, ports and listeners keep their connections;
//   - changed ones are restarted individually.
//
// Session tuning applies to outbound sessions as their links restart and
// to inbound sessions after a restart. Changing the node id or identity
// file needs a restart. Ports or listeners that cannot be bound are
// reported in the error; everything else is applied.
func (n *Node) Reload(next *config.Config) error {
	if !n.lockUnlessStopping() {
		return ErrNotRunning
	}
	defer n.lifecycle.Unlock()
	n.mu.RLock()
	running, prev := n.running, n.cfg
	n.mu.RUnlock()
	if !running {
		return ErrNotRunning
	}
	if next.Node.ID != prev.Node.ID || next.Node.IdentityKeyFile != prev.Node.IdentityKeyFile {
		return ErrRestartRequired
	}
	keys, err := peerKeys(next)
	if err != nil {
		return err
	}

	n.acceptor.SetPeers(keys)
	n.acceptor.SetAuthorize(buildTunnelAuthorizer(next))
	if err := n.forwarder.SetPolicy(n.forwarderPolicy(next)); err != nil {
		return err
	}
	n.mu.Lock()
	n.cfg = next
	n.pruneGuards(next.Tunnels)
	n.weights = peerWeights(next)
	n.policies = buildPeerPolicies(n.policies, next)
	n.bindPeers()
	n.split = parseSplitRouting(next.SOCKS5)
	n.mu.Unlock()

	errs := []error{n.applyListeners(next)}
	n.applyLinks(prev, next)
	if err := n.applyTunnels(prev, next); err != nil {
		errs = append(errs, err)
	}
	n.mu.RLock()
	rules := n.activeSteeringRulesLocked(next)
	n.mu.RUnlock()
	n.steering.SetMaxPerClient(next.Steering.MaxConnsPerIP)
	errs = append(errs, n.steering.Update(rules), n.applySOCKS5(prev, next))

	err = errors.Join(errs...)
	data := map[string]any{"ok": err == nil}
	if err != nil {
		data["error"] = err.Error()
	}
	n.events.publish(EventConfigApplied, data)
	n.log.Info("config reloaded", "err", err)
	return err
}

// lockUnlessStopping takes lifecycle, or gives up once the node is being
// stopped. A peer's shared operation reloads the node from one of the
// goroutines Stop waits for while it holds lifecycle.
func (n *Node) lockUnlessStopping() bool {
	for !n.lifecycle.TryLock() {
		if n.stopping.Load() {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
	return true
}

// applyLinks starts, keeps or restarts one link per peer. prev is nil on
// start.
func (n *Node) applyLinks(prev, next *config.Config) {
	depsChanged := prev == nil ||
		!reflect.DeepEqual(prev.Session, next.Session) ||
		!reflect.DeepEqual(prev.Local, next.Local) ||
		!reflect.DeepEqual(prev.Relay, next.Relay)
	deps := n.linkDeps(next)

	n.mu.Lock()
	current := n.links
	fresh := make(map[core.NodeID]*peerLink, len(next.Peers))
	var stale []*peerLink
	keys, _ := peerKeys(next) // validated by the caller
	// Fleet workers only serve tunnel-scoped rules. A second unscoped
	// link would double the dial budget and bypass member lane limits.
	peers := next.Peers
	if n.externalSteering && len(next.Tunnels) != 0 {
		peers = nil
	}
	for i := range peers {
		p := peers[i]
		id := core.NodeID(p.ID)
		if l := current[id]; l != nil && !depsChanged && reflect.DeepEqual(l.cfg, p) {
			fresh[id] = l
			delete(current, id)
			continue
		}
		key, _ := keys.KeyOf(id)
		routes, skipped := routesFor(next, p)
		for _, t := range skipped {
			n.log.Warn("transport not available in this build; endpoint skipped", "peer", p.ID, "transport", t)
		}
		fresh[id] = startLink(deps, p, key, routes)
	}
	for _, l := range current {
		stale = append(stale, l)
	}
	n.links = fresh
	n.mu.Unlock()

	// Restarted peers have their replacement in place before the old link
	// goes, so streams fail over to inbound sessions or the new link.
	for _, l := range stale {
		l.stop()
	}
}

func (n *Node) linkDeps(c *config.Config) linkDeps {
	return linkDeps{
		local:          n.identity,
		localID:        core.NodeID(c.Node.ID),
		caps:           n.localCaps(c),
		conn:           connConfig(c, n.log),
		standby:        c.Session.StandbyPaths,
		rotateBytes:    uint64(c.Session.RotateBytes),
		rotateInterval: c.Session.RotateInterval.D(),
		events:         n.events,
		serve:          n.serveSession,
		relayVias:      n.relayVias,
		hasConfiguredRelay: func(target core.NodeID) bool {
			for _, rr := range c.Relay.Routes {
				if core.NodeID(rr.Target) == target && len(rr.Hops) > 0 {
					return true
				}
			}
			return false
		},
		dialRelay:       n.dialRelay,
		reportDial:      n.dials.add,
		reconnectBudget: n.reconnectBudget,
		refusalProbe:    n.refusalProbe,
		log:             n.log.With("component", "link"),
	}
}

// baseLocals are the configured source addresses, before rotation.
func baseLocals(c *config.Config) mesh.Locals {
	return mesh.Locals{V4: parseAddrs(c.Local.IPv4Pool), V6: parseAddrs(c.Local.IPv6Pool)}
}

// peerSpec translates a peer's addresses and endpoints for mesh. The IPv6
// /64 is not dialed before Phase 4 (ADR-0011).
func peerSpec(p *config.Peer) mesh.PeerSpec {
	spec := mesh.PeerSpec{Addrs: append(parseAddrs(p.IPv4Pool), parseAddrs(p.IPv6Pool)...)}
	for i := range p.Endpoints {
		e := &p.Endpoints[i]
		if !e.Dialed() {
			continue // the peer dials us here (ADR-0017)
		}
		var fixed netip.Addr
		if serviceprofile.Managed(e.Transport) {
			target, _ := e.Options["target"].(string)
			fixed, _ = netip.ParseAddr(target)
			if !fixed.IsValid() {
				continue
			}
		}
		spec.Endpoints = append(spec.Endpoints, mesh.Endpoint{
			Profile: managedProfile(e.Transport, e.Options), Fixed: fixed, Transport: e.Transport, Ports: e.Ports, PortRange: [2]uint16{e.PortRange.Lo, e.PortRange.Hi}, Hop: e.HopInterval.D(),
			Family: mesh.ParseFamily(e.Family), Options: e.Options,
		})
	}
	return spec
}

func parseAddrs(ss []string) []netip.Addr {
	out := make([]netip.Addr, 0, len(ss))
	for _, s := range ss {
		if a, err := netip.ParseAddr(s); err == nil { // validated already
			out = append(out, a.Unmap())
		}
	}
	return out
}

func managedProfile(name string, opts map[string]any) string {
	if !serviceprofile.Managed(name) {
		return ""
	}
	unit, _ := opts["profile"].(string)
	return unit
}

func transportKnown(name string) bool {
	_, err := transport.Get(name)
	return err == nil
}
