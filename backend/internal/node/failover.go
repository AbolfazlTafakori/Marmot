package node

import (
	"context"
	"errors"
	"net/netip"
	"syscall"
	"time"

	"marmot/internal/core"
	"marmot/internal/mesh"
	"marmot/internal/session"
	"marmot/internal/transport/tcp"
)

// standbyFor is deliberately scoped to explicit primary/secondary exits.
// Never use a global peer link, another generation, or an over-quota exit
// as evidence for releasing stranded streams.
func (n *Node) standbyFor(primary *session.MPSession) *session.MPSession {
	tid, id := primary.TunnelID(), primary.Peer()
	n.mu.RLock()
	defer n.mu.RUnlock()
	tr := n.tunnels[tid]
	if !n.running || tr == nil || !tr.enabled || tr.links[id] == nil || tr.links[id].session() != primary ||
		tr.cfg.Policy.Routing != "standby" ||
		(tr.quota != nil && tr.quota.Exceeded()) {
		return nil
	}
	var best *session.MPSession
	var priority int
	for i := range tr.cfg.Members {
		m := &tr.cfg.Members[i]
		pid := core.NodeID(m.PeerID)
		if !m.IsEnabled() || m.Role != "exit" || m.Priority <= tr.memberPriorities[id] || tr.links[pid] == nil || (best != nil && m.Priority >= priority) {
			continue
		}
		if q := tr.memberQuotas[pid]; q != nil && q.Exceeded() {
			continue
		}
		if pol := n.policies[pid]; pol != nil && pol.quota.Exceeded() {
			continue
		}
		alt, ok := tr.links[pid].session().(*session.MPSession)
		if ok && alt != nil && live(alt) && meetsMinimum(alt.Stats(), tr.memberMinimum[pid]) {
			best, priority = alt, m.Priority
		}
	}
	return best
}

// Only direct transports terminating on a TCP listener can supply a
// definitive connection refusal. A failed helper or relay says nothing
// about the remote process. Unknown carriers keep the resume window.
func refusalCapable(meta session.PathMeta) bool {
	if meta.Profile != "" || isRelayed(meta) {
		return false
	}
	switch meta.Transport {
	case "tcp", "tls", "ws", "https", "http2", "grpc":
		return true
	}
	return false
}

// A refusal on another source address is not evidence about this path.
func matchesFailedRoute(c mesh.Candidate, failed mesh.Route) bool {
	return !c.Relayed() && c.Profile == "" && c.Transport == failed.Transport &&
		c.Remote == failed.Remote && failed.Local.IsValid() && (!c.Local.IsValid() || c.Local.Unmap() == failed.Local)
}

// refusalProbe dials remote from local and reports how that failed.
type refusalProbe func(ctx context.Context, remote netip.AddrPort, local netip.Addr) error

func dialRefusal(ctx context.Context, remote netip.AddrPort, local netip.Addr) error {
	conn, err := tcp.DialTCP(ctx, remote, local)
	if err == nil {
		_ = conn.Close()
	}
	return err
}

// Confirm failure independently of the normal Join loop. During shutdown a
// TCP listener can still accept a SYN and reset the handshake. Waiting for
// the planner to retry that route can take the entire quarantine interval.
func (l *peerLink) checkFailure(info session.PathInfo) {
	if l.ctx.Err() != nil {
		return
	}
	primary, ok := l.session().(*session.MPSession)
	if !ok {
		return
	}
	since, grace := primary.BeginFailoverCheck(info.ID)
	if grace == 0 || grace >= l.deps.conn.DeadAfter {
		return
	}
	backup := l.deps.standbyFor(primary)
	if backup == nil {
		return
	}
	backup.ProbeStandby()
	timer := time.NewTimer(grace / 2)
	defer timer.Stop()
	wait := func() bool {
		select {
		case <-l.ctx.Done():
			return false
		case <-primary.Done():
			return false
		case <-backup.Done():
			return false
		case <-timer.C:
			return true
		}
	}
	if !wait() || !primary.RepeatFailoverProbe(since) {
		return
	}
	timer.Reset(grace - grace/2)
	if !wait() {
		return
	}
	if l.ctx.Err() != nil || !primary.Stranded(since) || !backup.StandbyConfirmed(since) {
		return
	}
	// Only retry a currently configured direct endpoint. A timeout is
	// ambiguous and leaves the full session resume window intact.
	failed := routeOf(info.Meta)
	for _, c := range l.routes.build(time.Now()) {
		if !matchesFailedRoute(c, failed) {
			continue
		}
		// A fleet-wide outage must not create an unbounded dial burst.
		if !l.deps.reconnectBudget.try() {
			return
		}
		ctx, cancel := context.WithTimeout(l.ctx, grace)
		probe := l.deps.refusalProbe
		if probe == nil {
			probe = dialRefusal
		}
		err := probe(ctx, c.Remote, failed.Local)
		cancel()
		l.deps.reconnectBudget.release()
		if err == nil {
			return
		}
		if !errors.Is(err, syscall.ECONNREFUSED) || l.ctx.Err() != nil || l.deps.standbyFor(primary) != backup || !backup.StandbyConfirmed(since) {
			return
		}
		if primary.EndIfStranded(since) {
			l.deps.log.Info("unreachable primary released for standby", "tunnel", primary.TunnelID(), "backup", backup.Peer(), "grace", grace)
		}
		return
	}
}
