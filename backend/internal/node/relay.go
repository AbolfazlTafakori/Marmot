package node

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/mesh"
	"marmot/internal/session"
	"marmot/internal/transport"
)

// Relay routing (ADR-0012): a relayed path is a path of the end-to-end
// session that runs inside a path stream through a relay node. The relay
// pipes ciphertext of the end-to-end session; it never sees user bytes.
//
// Only sessions whose active path is direct carry path streams, at the
// origin and at every relay, so relayed paths never nest.

// relayReplyTimeout bounds the wait for each hop to answer a path stream.
const relayReplyTimeout = 10 * time.Second

// maxTransitPaths bounds concurrent relayed path streams through one node so
// transit traffic cannot exhaust local file descriptors or memory.
const maxTransitPaths = 256

// relayMetaPrefix marks the remote of a relayed path in PathMeta.
const relayMetaPrefix = "via "

// errNoDirectSession means the node has no session with a direct active
// path to the next hop.
var errNoDirectSession = errors.New("node: no direct session to next hop")

// relayAddr is the address of either end of a relayed path.
type relayAddr string

func (a relayAddr) Network() string { return "marmot-relay" }
func (a relayAddr) String() string  { return string(a) }

// streamConn adapts a path stream to transport.Conn.
type streamConn struct {
	session.Stream
	local, remote relayAddr
}

func (c *streamConn) LocalAddr() net.Addr  { return c.local }
func (c *streamConn) RemoteAddr() net.Addr { return c.remote }

// SetDeadline lets the session layer bound the handshake on a relayed path.
func (c *streamConn) SetDeadline(t time.Time) error {
	return errors.Join(c.SetReadDeadline(t), c.SetWriteDeadline(t))
}

// directSession returns a live, ready session to id whose active path is
// direct: the outbound one if it qualifies, else the newest inbound one.
func (n *Node) directSession(id core.NodeID) session.PeerSession {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if !n.running {
		return nil
	}
	if l := n.links[id]; l != nil {
		if s := l.session(); s != nil && directReady(s) {
			return s
		}
	}
	var best session.PeerSession
	for _, s := range n.acceptor.Sessions() {
		if s.Peer() == id && directReady(s) && (best == nil || s.Started().After(best.Started())) {
			best = s
		}
	}
	return best
}

// directReady reports whether s is live, ready and runs on a direct path.
func directReady(s session.PeerSession) bool {
	if !live(s) {
		return false
	}
	st := s.Stats()
	if !st.Ready {
		return false
	}
	for i := range st.Paths {
		if st.Paths[i].Active {
			return !isRelayed(st.Paths[i].Meta)
		}
	}
	return false
}

func isRelayed(m session.PathMeta) bool { return m.Transport == mesh.TransportRelay }

// relayVias lists the relay chains that could reach target:
//  1. Explicit multi-hop routes configured under [[relay.routes]] (encoded as
//     "r1->r2" so mesh.Planner tracks each chain independently), whose first
//     hop has a live direct session.
//  2. Every other configured peer with a direct session as a 1-hop relay.
func (n *Node) relayVias(target core.NodeID) []core.NodeID {
	n.mu.RLock()
	if !n.running || n.cfg.Relay.MaxHops < 2 {
		n.mu.RUnlock()
		return nil
	}
	maxHops := n.cfg.Relay.MaxHops
	configuredRoutes := make([][]string, 0, len(n.cfg.Relay.Routes))
	for _, rr := range n.cfg.Relay.Routes {
		if core.NodeID(rr.Target) == target && len(rr.Hops) > 0 && len(rr.Hops)+1 <= maxHops {
			configuredRoutes = append(configuredRoutes, rr.Hops)
		}
	}
	ids := make([]core.NodeID, 0, len(n.cfg.Peers))
	for i := range n.cfg.Peers {
		if id := core.NodeID(n.cfg.Peers[i].ID); id != target {
			ids = append(ids, id)
		}
	}
	n.mu.RUnlock()

	var out []core.NodeID
	seen := make(map[core.NodeID]bool)
	for _, hops := range configuredRoutes {
		firstHop := core.NodeID(hops[0])
		if n.directSession(firstHop) == nil {
			continue
		}
		chain := core.NodeID(strings.Join(hops, "->"))
		if !seen[chain] {
			seen[chain] = true
			out = append(out, chain)
		}
	}
	for _, id := range ids {
		if n.directSession(id) != nil && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// dialRelay opens a path stream to target through via (which may be a single
// hop "r1" or a multi-hop chain "r1->r2") and waits until every hop answers.
func (n *Node) dialRelay(ctx context.Context, via, target core.NodeID) (transport.Conn, error) {
	parts := strings.Split(string(via), "->")
	hops := make([]core.NodeID, 0, len(parts)+1)
	for _, p := range parts {
		if p != "" {
			hops = append(hops, core.NodeID(p))
		}
	}
	hops = append(hops, target)
	return n.DialRelayRoute(ctx, hops)
}

// DialRelayRoute opens a multi-hop path stream along hops (e.g. [R1, R2, E])
// where hops[0] is the first direct peer and hops[len(hops)-1] is the final
// target. It enforces MaxHops, loop-freeness, and direct first-hop readiness.
func (n *Node) DialRelayRoute(ctx context.Context, hops []core.NodeID) (transport.Conn, error) {
	if len(hops) < 2 {
		return nil, errors.New("node: relay route requires at least one intermediate hop and target")
	}
	cfg := n.Config()
	self := core.NodeID(cfg.Node.ID)
	if len(hops) > cfg.Relay.MaxHops {
		return nil, fmt.Errorf("node: relay route length %d exceeds max_hops %d", len(hops), cfg.Relay.MaxHops)
	}
	seen := map[core.NodeID]bool{self: true}
	for _, h := range hops {
		if seen[h] {
			return nil, fmt.Errorf("node: loop detected in relay route %v", hops)
		}
		seen[h] = true
	}
	s := n.directSession(hops[0])
	if s == nil {
		return nil, fmt.Errorf("relay %s: %w", hops[0], errNoDirectSession)
	}
	return openPath(ctx, s, hops[1:], relayAddr(cfg.Node.ID), relayAddr(relayMetaPrefix+string(hops[0])))
}

// openPath opens a path stream with route on s and waits for its answer.
func openPath(ctx context.Context, s session.PeerSession, route []core.NodeID, local, remote relayAddr) (transport.Conn, error) {
	st, err := s.OpenStream(ctx, frame.StreamHeader{Path: true, Route: route})
	if err != nil {
		return nil, err
	}
	actx, cancel := context.WithTimeout(ctx, relayReplyTimeout)
	defer cancel()
	if aw, ok := st.(interface{ AwaitReply(context.Context) error }); ok {
		if err := aw.AwaitReply(actx); err != nil {
			_ = st.Close()
			return nil, err
		}
	}
	return &streamConn{Stream: st, local: local, remote: remote}, nil
}

// servePath handles a path stream that arrived on s: as its last hop it
// hands the stream to the session acceptor; otherwise it relays it to the
// next hop if this node allows transit.
func (n *Node) servePath(ctx context.Context, s session.PeerSession, st session.Stream, h frame.StreamHeader) {
	from := s.Peer()
	if len(h.Route) == 0 {
		if _, err := st.Write([]byte{frame.ReplyOK}); err != nil {
			_ = st.Close()
			return
		}
		conn := &streamConn{Stream: st, local: relayAddr(n.Config().Node.ID), remote: relayAddr(relayMetaPrefix + string(from))}
		meta := session.PathMeta{Transport: mesh.TransportRelay, Local: conn.local.String(), Remote: conn.remote.String()}
		if err := n.acceptorHandle(ctx, conn, meta); err != nil {
			n.log.Debug("relayed path rejected", "via", from, "err", err)
		}
		return
	}
	code, next := n.transitCheck(from, h.Route)
	if code != frame.ReplyOK {
		n.log.Debug("relay transit refused", "from", from, "route", h.Route, "code", code)
		_, _ = st.Write([]byte{code})
		_ = st.Close()
		return
	}
	out, err := openPath(ctx, next, h.Route[1:], relayAddr(n.Config().Node.ID), relayAddr(h.Route[0]))
	if err != nil {
		code := frame.ReplyUnreachable
		var re *session.ReplyError
		if errors.As(err, &re) {
			code = re.Code
		}
		_, _ = st.Write([]byte{code})
		_ = st.Close()
		return
	}
	if _, err := st.Write([]byte{frame.ReplyOK}); err != nil {
		_ = st.Close()
		_ = out.Close()
		return
	}
	n.transit.Add(1)
	defer n.transit.Add(-1)
	n.log.Debug("relaying path", "from", from, "to", h.Route[0])
	up, down := core.Pipe(st, out)
	n.transitBytes.Add(uint64(up + down))
}

// transitCheck decides whether a path stream from may be relayed along
// route, and returns the session to its next hop.
func (n *Node) transitCheck(from core.NodeID, route []core.NodeID) (byte, session.PeerSession) {
	cfg := n.Config()
	self := core.NodeID(cfg.Node.ID)
	switch {
	case !cfg.Relay.AllowTransit:
		return frame.ReplyDenied, nil
	case len(route) >= cfg.Relay.MaxHops: // route plus the hop it came on
		return frame.ReplyDenied, nil
	case n.transit.Load() >= maxTransitPaths:
		return frame.ReplyDenied, nil
	case n.tunnelOverQuota("", from) || n.tunnelOverQuota("", route[0]):
		return frame.ReplyDenied, nil
	}
	seen := map[core.NodeID]bool{self: true, from: true}
	for _, hop := range route {
		if seen[hop] {
			return frame.ReplyDenied, nil // a loop
		}
		seen[hop] = true
	}
	next := n.directSession(route[0])
	if next == nil {
		return frame.ReplyUnreachable, nil
	}
	return frame.ReplyOK, next
}

func (n *Node) acceptorHandle(ctx context.Context, conn transport.Conn, meta session.PathMeta) error {
	n.mu.RLock()
	acc := n.acceptor
	n.mu.RUnlock()
	return acc.Handle(ctx, conn, meta)
}

// routeOf converts a live path to the route mesh scores diversity on.
func routeOf(m session.PathMeta) mesh.Route {
	if isRelayed(m) {
		return mesh.Route{Transport: m.Transport, Via: core.NodeID(strings.TrimPrefix(m.Remote, relayMetaPrefix))}
	}
	r := mesh.Route{Profile: m.Profile, Transport: m.Transport}
	if ap, err := netip.ParseAddrPort(m.Remote); err == nil {
		r.Remote = netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
	}
	if l, err := netip.ParseAddrPort(m.Local); err == nil {
		r.Local = l.Addr().Unmap()
	}
	return r
}
