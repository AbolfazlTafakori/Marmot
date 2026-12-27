package node

import (
	"context"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/session"
)

// The exit guard decides, for every tunnel with more than one exit, when a
// primary has failed and when it may lead again (ADR-0026). New streams
// already avoid an exit that stopped answering. The guard adds what one
// stream cannot see: it frees streams stuck on an exit that is gone, moves
// away from an exit that answers but works badly, and does not go back to
// one that keeps failing.
const (
	guardTick    = 250 * time.Millisecond
	downHold     = time.Second            // a stall shorter than this is not a failure
	badHold      = 5 * time.Second        // quality must be bad for this long; good moments count half against it
	badRTT       = 600 * time.Millisecond // and this slow, whatever the other exits do
	badRTTFactor = 4                      // and this much slower than the best other exit
	failbackMax  = 5 * time.Minute
	strikeMemory = 10 * time.Minute // failures further apart than this are unrelated
)

type memberKey struct{ tunnel, peer core.NodeID }

// exitGuard is the record of one exit member. Guarded by Node.guardMu.
type exitGuard struct {
	wasReady  bool
	downSince time.Time
	badFor    time.Duration
	until     time.Time // stays behind the other exits until then
	failedAt  time.Time
	strikes   int
}

// fail records a failure: each one soon after the last doubles the time
// the exit must prove itself.
func (g *exitGuard) fail(now time.Time, hold time.Duration) {
	if !g.failedAt.IsZero() && now.Sub(g.failedAt) > strikeMemory {
		g.strikes = 0
	}
	g.failedAt = now
	if g.strikes < 16 {
		g.strikes++
	}
	g.until = now.Add(min(hold<<(g.strikes-1), max(hold, failbackMax)))
}

// exitView is what the guard sees of one exit member at a tick.
type exitView struct {
	peer     core.NodeID
	priority int
	sessions []*session.MPSession
	ready    bool
	loss     float64
	rtt      time.Duration
}

func (n *Node) guardLoop(ctx context.Context) {
	defer n.wg.Done()
	t := time.NewTicker(guardTick)
	defer t.Stop()
	var periods quotaPeriods
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			n.guardExits(now)
			periods.check(n, now)
		}
	}
}

// guardedTunnel is one tunnel with a choice of exits.
type guardedTunnel struct {
	id     core.NodeID
	policy config.TunnelPolicy
	exits  []exitView
}

func (n *Node) guardedTunnels() []guardedTunnel {
	n.mu.RLock()
	defer n.mu.RUnlock()
	var out []guardedTunnel
	if !n.running {
		return nil
	}
	var inbound []session.PeerSession
	for tid, tr := range n.tunnels {
		if !tr.enabled {
			continue
		}
		g := guardedTunnel{id: tid, policy: tr.cfg.Policy}
		// An idle peer speaks once per probe interval.
		g.policy.FailoverAfter = max(g.policy.FailoverAfter, 4*n.cfg.Session.ProbeInterval)
		for i := range tr.cfg.Members {
			m := &tr.cfg.Members[i]
			if !m.IsEnabled() || m.Role != "exit" {
				continue
			}
			v := exitView{peer: core.NodeID(m.PeerID), priority: m.Priority}
			if l := tr.links[v.peer]; l != nil {
				if s, ok := l.session().(*session.MPSession); ok && s != nil {
					v.sessions = append(v.sessions, s)
				}
			}
			g.exits = append(g.exits, v)
		}
		if len(g.exits) < 2 {
			continue
		}
		if inbound == nil && n.acceptor != nil {
			inbound = n.acceptor.Sessions()
		}
		for _, ps := range inbound {
			s, ok := ps.(*session.MPSession)
			if !ok || s.TunnelID() != tid {
				continue
			}
			for i := range g.exits {
				if g.exits[i].peer == s.Peer() {
					g.exits[i].sessions = append(g.exits[i].sessions, s)
				}
			}
		}
		for i := range g.exits {
			g.exits[i].look(tr.memberMinimum[g.exits[i].peer])
		}
		out = append(out, g)
	}
	return out
}

func (v *exitView) look(minimum int) {
	for _, s := range v.sessions {
		if !live(s) {
			continue
		}
		st, _ := s.RoutingStats()
		p, ok := activePath(st)
		if !ok || !meetsMinimum(st, minimum) || st.AwaitingProgress {
			continue
		}
		if loss := s.RouteLoss(); !v.ready || p.RTT < v.rtt {
			v.rtt, v.loss = p.RTT, loss
		}
		v.ready = true
	}
}

func (n *Node) guardExits(now time.Time) {
	tunnels := n.guardedTunnels()
	for ti := range tunnels {
		t := &tunnels[ti]
		after := t.policy.FailoverAfter.D()
		for i := range t.exits {
			v := &t.exits[i]
			var best *exitView
			for j := range t.exits {
				if o := &t.exits[j]; j != i && o.ready && (best == nil || o.rtt < best.rtt) {
					best = o
				}
			}
			n.judgeExit(t, v, best, now)
			if best == nil {
				continue // waiting is better than ending streams for nothing
			}
			for _, s := range v.sessions {
				if live(s) && s.Silence(now) >= after && s.EndIfSilent(after) {
					n.exitLost(memberKey{t.id, v.peer}, now, t.policy.FailbackAfter.D())
					n.log.Warn("exit unreachable, its streams were released", "tunnel", t.id, "peer", v.peer, "after", after, "standby", best.peer)
					n.events.publish(EventFailover, map[string]any{"tunnel": string(t.id), "peer": string(v.peer), "to": string(best.peer), "reason": "unreachable"})
				}
			}
		}
	}
}

// judgeExit updates the record of one exit.
func (n *Node) judgeExit(t *guardedTunnel, v, best *exitView, now time.Time) {
	hold := t.policy.FailbackAfter.D()
	n.guardMu.Lock()
	defer n.guardMu.Unlock()
	key := memberKey{t.id, v.peer}
	g := n.guards[key]
	if g == nil {
		g = &exitGuard{}
		n.guards[key] = g
	}
	if !v.ready {
		if g.downSince.IsZero() {
			g.downSince = now
		}
		if g.wasReady && now.Sub(g.downSince) < downHold {
			return
		}
		if g.wasReady {
			// A clean disconnect can remove the session before EndIfSilent
			// sees it. Report the standby once, after the same down hold.
			if now.After(g.until) && t.policy.Routing == "standby" && best != nil {
				n.reportDisconnected(t, v)
			}
			g.fail(now, hold)
		} else if !g.until.IsZero() && g.until.Before(now.Add(hold)) {
			g.until = now.Add(hold) // the proof of health starts once it is back
		}
		g.wasReady, g.badFor = false, 0
		return
	}
	g.wasReady, g.downSince = true, time.Time{}
	limit := float64(t.policy.FailoverLoss) / 100
	bad := best != nil && ((limit > 0 && v.loss >= limit && best.loss < v.loss/2) ||
		(v.rtt >= badRTT && v.rtt >= badRTTFactor*best.rtt))
	if !bad {
		g.badFor = max(0, g.badFor-guardTick/2)
		return
	}
	if g.badFor = min(g.badFor+guardTick, badHold); g.badFor < badHold {
		return
	}
	if now.After(g.until) {
		n.log.Warn("exit is degraded, new streams use the standby", "tunnel", t.id, "peer", v.peer, "loss", v.loss, "rtt", v.rtt, "standby", best.peer)
		n.events.publish(EventFailover, map[string]any{"tunnel": string(t.id), "peer": string(v.peer), "to": string(best.peer), "reason": "degraded"})
		g.fail(now, hold)
	} else if u := now.Add(hold); g.until.Before(u) {
		g.until = u
	}
}

func (n *Node) reportDisconnected(t *guardedTunnel, lost *exitView) {
	for _, s := range lost.sessions {
		if live(s) {
			return
		}
	}
	var target *exitView
	for i := range t.exits {
		other := &t.exits[i]
		if other.peer == lost.peer {
			continue
		}
		if other.priority <= lost.priority {
			return
		}
		if !other.ready {
			continue
		}
		if target == nil || other.priority < target.priority || other.priority == target.priority && other.rtt < target.rtt {
			target = other
		}
	}
	if target != nil {
		n.events.publish(EventFailover, map[string]any{"tunnel": string(t.id), "peer": string(lost.peer), "to": string(target.peer), "reason": "unreachable"})
	}
}

// exitLost records a failure the ticks may not have seen as one, because
// the exit was up too briefly before.
func (n *Node) exitLost(key memberKey, now time.Time, hold time.Duration) {
	n.guardMu.Lock()
	defer n.guardMu.Unlock()
	if g := n.guards[key]; g != nil && (g.wasReady || g.until.IsZero()) {
		g.fail(now, hold)
		g.wasReady = false
	}
}

// demoted reports whether an exit must stay behind the others for now.
func (n *Node) demoted(tunnel, peer core.NodeID, now time.Time) bool {
	n.guardMu.Lock()
	defer n.guardMu.Unlock()
	g := n.guards[memberKey{tunnel, peer}]
	return g != nil && now.Before(g.until)
}

// pruneGuards forgets members that are no longer configured.
func (n *Node) pruneGuards(tunnels []config.Tunnel) {
	keep := map[memberKey]bool{}
	for i := range tunnels {
		for j := range tunnels[i].Members {
			keep[memberKey{core.NodeID(tunnels[i].ID), core.NodeID(tunnels[i].Members[j].PeerID)}] = true
		}
	}
	n.guardMu.Lock()
	defer n.guardMu.Unlock()
	for k := range n.guards {
		if !keep[k] {
			delete(n.guards, k)
		}
	}
}
