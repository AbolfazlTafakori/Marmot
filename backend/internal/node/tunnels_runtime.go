package node

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"reflect"
	"slices"
	"sort"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/session"
	"marmot/internal/socks5"
	"marmot/internal/steering"
)

// TunnelState represents the runtime lifecycle state of an independent Tunnel.
type TunnelState string

// Tunnel lifecycle states (Section 3).
const (
	TunnelStateInactive TunnelState = "inactive"
	TunnelStateStarting TunnelState = "starting"
	TunnelStateReady    TunnelState = "ready"
	TunnelStateDegraded TunnelState = "degraded"
	TunnelStateDraining TunnelState = "draining"
	TunnelStateStopped  TunnelState = "stopped"
	TunnelStateError    TunnelState = "error"
)

// ErrTunnelNotFound is returned when an operation targets an unknown TunnelID.
var ErrTunnelNotFound = errors.New("node: tunnel not found")

// ErrTunnelQuotaExceeded is returned when a tunnel's hard byte quota is reached.
var ErrTunnelQuotaExceeded = errors.New("node: tunnel traffic quota exceeded")

// TunnelStatus is a point-in-time snapshot of one independent Tunnel.
type TunnelStatus struct {
	Policy        config.TunnelPolicy
	ID            string
	Name          string
	Enabled       bool
	State         TunnelState
	Mode          string
	Profile       string
	Routing       string
	Generation    uint64
	ReadyMembers  int
	TotalMembers  int
	ActiveLanes   int
	StandbyLanes  int
	BytesUsed     uint64
	QuotaBytes    uint64
	QuotaExceeded bool
	LastError     string
	UpdatedAt     time.Time
	Members       []TunnelMemberStatus
	Services      []config.TunnelService
}

// TunnelPathStatus keeps live path counters separate from lifetime quotas.
type TunnelPathStatus struct {
	LaneDecision string
	Session      string
	Version      int
	Path         session.PathInfo
}

// TunnelMemberStatus reports the live status of one member inside a Tunnel.
type TunnelMemberStatus struct {
	SourceIPs []string
	Paths     []TunnelPathStatus
	PeerID    string
	Role      string
	Weight    int
	Priority  int
	Enabled   bool
	Ready     bool
	Lanes     int
	BytesUsed uint64
}

type tunnelRuntime struct {
	id        core.NodeID
	name      string
	gen       uint64
	cfg       config.Tunnel
	enabled   bool
	state     TunnelState
	lastErr   string
	updatedAt time.Time

	quota            *core.QuotaCounter
	limiter          *core.RateLimiter
	serviceQuotas    map[string]*core.QuotaCounter
	memberQuotas     map[core.NodeID]*core.QuotaCounter
	memberLimiters   map[core.NodeID]*core.RateLimiter
	memberWeights    map[core.NodeID]int
	memberPriorities map[core.NodeID]int
	memberMinimum    map[core.NodeID]int
	allowedMembers   map[core.NodeID]bool

	links    map[core.NodeID]*peerLink
	socks    []*socks5.Server
	splitDNS []*splitDNSServer
}

func newTunnelRuntime(t config.Tunnel, prev *tunnelRuntime) *tunnelRuntime {
	gen := uint64(1)
	if prev != nil {
		gen = prev.gen + 1
	}
	var qc *core.QuotaCounter
	var lim *core.RateLimiter
	if prev != nil && prev.quota != nil {
		prev.quota.SetLimit(uint64(t.Policy.Quota))
		qc = prev.quota
	} else {
		qc = core.NewQuotaCounter(uint64(t.Policy.Quota))
	}
	if prev != nil && prev.limiter != nil && t.Policy.RateBps > 0 {
		prev.limiter.SetRate(int64(t.Policy.RateBps))
		lim = prev.limiter
	} else if t.Policy.RateBps > 0 {
		lim = core.NewRateLimiter(int64(t.Policy.RateBps))
	}

	mQuotas := make(map[core.NodeID]*core.QuotaCounter, len(t.Members))
	mLimiters := make(map[core.NodeID]*core.RateLimiter, len(t.Members))
	mWeights := make(map[core.NodeID]int, len(t.Members))
	minimum := make(map[core.NodeID]int, len(t.Members))
	mPriorities := make(map[core.NodeID]int, len(t.Members))
	allowed := make(map[core.NodeID]bool, len(t.Members))

	for i := range t.Members {
		m := &t.Members[i]
		pid := core.NodeID(m.PeerID)
		// Disabled members keep usage, including charges from draining streams.
		if prev != nil && prev.memberQuotas[pid] != nil {
			prev.memberQuotas[pid].SetLimit(uint64(m.Quota))
			mQuotas[pid] = prev.memberQuotas[pid]
		} else {
			mQuotas[pid] = core.NewQuotaCounter(uint64(m.Quota))
		}
		if !m.IsEnabled() {
			continue
		}
		allowed[pid] = true
		mWeights[pid] = m.Weight
		mPriorities[pid] = m.Priority
		minimum[pid] = m.EffectivePolicy(t.Policy).MinReadyLanes
		if m.RateBps > 0 {
			if prev != nil && prev.memberLimiters[pid] != nil {
				prev.memberLimiters[pid].SetRate(int64(m.RateBps))
				mLimiters[pid] = prev.memberLimiters[pid]
			} else {
				mLimiters[pid] = core.NewRateLimiter(int64(m.RateBps))
			}
		}
	}

	state := TunnelStateStopped
	if t.IsEnabled() {
		state = TunnelStateStarting
	}
	return &tunnelRuntime{
		id:               core.NodeID(t.ID),
		name:             t.Name,
		gen:              gen,
		cfg:              t,
		enabled:          t.IsEnabled(),
		state:            state,
		updatedAt:        time.Now(),
		quota:            qc,
		limiter:          lim,
		memberQuotas:     mQuotas,
		memberLimiters:   mLimiters,
		memberWeights:    mWeights,
		memberPriorities: mPriorities,
		memberMinimum:    minimum,
		allowedMembers:   allowed,
		links:            map[core.NodeID]*peerLink{},
	}
}

func (tr *tunnelRuntime) stopServicesAndLinks() {
	for _, s := range tr.socks {
		_ = s.Close()
	}
	tr.socks = nil
	for _, d := range tr.splitDNS {
		_ = d.Close()
	}
	tr.splitDNS = nil
	for _, l := range tr.links {
		l.stop()
	}
	tr.links = map[core.NodeID]*peerLink{}
}

// buildTunnelAuthorizer builds the receiver-side Acceptor authorization func.
// Legacy unscoped sessions (tunnelID == "") remain permitted for configured peers;
// tunnel-scoped sessions require an enabled matching Tunnel with peer as an
// enabled member.
func buildTunnelAuthorizer(c *config.Config) func(peer, tunnelID core.NodeID) bool {
	allowed := make(map[core.NodeID]map[core.NodeID]bool, len(c.Tunnels))
	for i := range c.Tunnels {
		t := &c.Tunnels[i]
		if !t.IsEnabled() {
			continue
		}
		tid := core.NodeID(t.ID)
		m := make(map[core.NodeID]bool, len(t.Members))
		for j := range t.Members {
			if t.Members[j].IsEnabled() {
				m[core.NodeID(t.Members[j].PeerID)] = true
			}
		}
		allowed[tid] = m
	}
	return func(peer, tunnelID core.NodeID) bool {
		if tunnelID == "" {
			return true
		}
		members := allowed[tunnelID]
		return members != nil && members[peer]
	}
}

// tunnelHotUpdatable reports whether changing prev -> next can be applied live
// in-place (name, profile, routing policy, quotas, rate limits, member weights)
// without restarting any link, session, or listener.
func tunnelHotUpdatable(prev, next *config.Tunnel) bool {
	if prev.ID != next.ID || prev.IsEnabled() != next.IsEnabled() || prev.Mode != next.Mode {
		return false
	}
	if len(prev.Members) != len(next.Members) || len(prev.Services) != len(next.Services) {
		return false
	}
	for i := range prev.Members {
		pm, nm := &prev.Members[i], &next.Members[i]
		if !slices.Equal(pm.SourceIPs, nm.SourceIPs) || pm.PeerID != nm.PeerID || pm.Role != nm.Role || pm.IsEnabled() != nm.IsEnabled() {
			return false
		}
	}
	for i := range prev.Services {
		ps, ns := &prev.Services[i], &next.Services[i]
		if ps.ID != ns.ID || ps.Kind != ns.Kind || ps.Bind != ns.Bind || ps.Port != ns.Port ||
			ps.TargetPort != ns.TargetPort || ps.Class != ns.Class ||
			!slices.Equal(ps.Protocols, ns.Protocols) || !slices.Equal(ps.AllowedTargets, ns.AllowedTargets) {
			return false
		}
	}
	return true
}

func (tr *tunnelRuntime) applyHotUpdate(next config.Tunnel) {
	for id, l := range tr.links {
		before, after := tr.cfg.PolicyFor(string(id)), next.PolicyFor(string(id))
		if before.TargetActiveLanes != after.TargetActiveLanes || before.WarmStandbyLanes != after.WarmStandbyLanes || before.MaxTotalLanes != after.MaxTotalLanes {
			l.updateLanes(after.TargetActiveLanes, after.TargetActiveLanes+after.WarmStandbyLanes)
		}
	}
	tr.name = next.Name
	tr.cfg = next
	tr.updatedAt = time.Now()
	if next.Policy.Quota > 0 {
		if tr.quota != nil {
			tr.quota.SetLimit(uint64(next.Policy.Quota))
		} else {
			tr.quota = core.NewQuotaCounter(uint64(next.Policy.Quota))
		}
	} else if tr.quota != nil {
		tr.quota.SetLimit(0)
	}
	if next.Policy.RateBps > 0 {
		if tr.limiter != nil {
			tr.limiter.SetRate(int64(next.Policy.RateBps))
		} else {
			tr.limiter = core.NewRateLimiter(int64(next.Policy.RateBps))
		}
	} else if tr.limiter != nil {
		tr.limiter.SetRate(0)
	}
	// Route selection retains these snapshots after releasing n.mu.
	// Publish new maps instead of mutating the previous generation.
	tr.memberMinimum = make(map[core.NodeID]int, len(next.Members))
	tr.memberWeights = make(map[core.NodeID]int, len(next.Members))
	tr.memberPriorities = make(map[core.NodeID]int, len(next.Members))
	for i := range next.Members {
		m := &next.Members[i]
		pid := core.NodeID(m.PeerID)
		if !m.IsEnabled() {
			continue
		}
		tr.memberWeights[pid] = m.Weight

		tr.memberPriorities[pid] = m.Priority
		tr.memberMinimum[pid] = m.EffectivePolicy(next.Policy).MinReadyLanes
		if m.Quota > 0 {
			if q := tr.memberQuotas[pid]; q != nil {
				q.SetLimit(uint64(m.Quota))
			} else {
				tr.memberQuotas[pid] = core.NewQuotaCounter(uint64(m.Quota))
			}
		} else if q := tr.memberQuotas[pid]; q != nil {
			q.SetLimit(0)
		}
		if m.RateBps > 0 {
			if lim := tr.memberLimiters[pid]; lim != nil {
				lim.SetRate(int64(m.RateBps))
			} else {
				tr.memberLimiters[pid] = core.NewRateLimiter(int64(m.RateBps))
			}
		} else if lim := tr.memberLimiters[pid]; lim != nil {
			lim.SetRate(0)
		}
	}
}

func tunnelPeersUnchanged(t *config.Tunnel, prevPeers, nextPeers map[core.NodeID]config.Peer) bool {
	for i := range t.Members {
		pid := core.NodeID(t.Members[i].PeerID)
		pp, ok1 := prevPeers[pid]
		np, ok2 := nextPeers[pid]
		if ok1 != ok2 || !reflect.DeepEqual(pp, np) {
			return false
		}
	}
	return true
}

// applyTunnels reconciles Node.tunnels against cfg.Tunnels with diff
// classification (Phase 05, Section 4.5):
//   - Unchanged tunnels keep their exact live runtime, links, and sessions.
//   - Hot-updatable tunnels (name, profile, weights, quotas, rate limits)
//     update in-place with zero session restart and zero stream resets.
//   - Only tunnels with structural/endpoint changes are swapped to a new
//     generation; removed or disabled tunnels are stopped and revoked.
func (n *Node) applyTunnels(prevCfg, cfg *config.Config) error {
	peersByID := make(map[core.NodeID]config.Peer, len(cfg.Peers))
	for i := range cfg.Peers {
		peersByID[core.NodeID(cfg.Peers[i].ID)] = cfg.Peers[i]
	}
	prevPeersByID := map[core.NodeID]config.Peer{}
	depsChanged := prevCfg == nil
	if prevCfg != nil {
		for i := range prevCfg.Peers {
			prevPeersByID[core.NodeID(prevCfg.Peers[i].ID)] = prevCfg.Peers[i]
		}
		depsChanged = !reflect.DeepEqual(prevCfg.Session, cfg.Session) ||
			!reflect.DeepEqual(prevCfg.Local, cfg.Local) ||
			!reflect.DeepEqual(prevCfg.Relay, cfg.Relay)
	}
	baseDeps := n.linkDeps(cfg)

	n.mu.Lock()
	prevMap := n.tunnels
	nextMap := make(map[core.NodeID]*tunnelRuntime, len(cfg.Tunnels))
	var toStop []*tunnelRuntime
	var toRevoke []core.NodeID
	var toStart []*tunnelRuntime

	for i := range cfg.Tunnels {
		tc := cfg.Tunnels[i]
		tid := core.NodeID(tc.ID)
		prev := prevMap[tid]
		if prev != nil && !depsChanged && tunnelPeersUnchanged(&tc, prevPeersByID, peersByID) {
			if reflect.DeepEqual(prev.cfg, tc) {
				// 100% unchanged: preserve live links, sessions, and listeners untouched.
				nextMap[tid] = prev
				continue
			}
			if tunnelHotUpdatable(&prev.cfg, &tc) {
				// Hot-update metadata/weights/quotas/rates in place without restart.
				prev.applyHotUpdate(tc)
				nextMap[tid] = prev
				continue
			}
		}
		tr := newTunnelRuntime(tc, prev)
		n.bindTunnel(tr)
		if prev != nil {
			toStop = append(toStop, prev)
			if !tr.enabled {
				toRevoke = append(toRevoke, prev.id)
			}
		}
		nextMap[tid] = tr
		if tr.enabled {
			toStart = append(toStart, tr)
		}
	}
	for tid, prev := range prevMap {
		if _, exists := nextMap[tid]; !exists {
			toStop = append(toStop, prev)
			toRevoke = append(toRevoke, tid)
		}
	}
	n.tunnels = nextMap
	if n.acceptor != nil {
		for _, s := range n.acceptor.Sessions() {
			n.applyInboundLanesLocked(s)
		}
	}
	n.mu.Unlock()

	var errs []error
	// Start replacement/new tunnels BEFORE tearing down replaced old ones so
	// healthy traffic has minimal disruption and offline new tunnels enter
	// starting/pending state without breaking untouched tunnels.
	for _, tr := range toStart {
		if err := n.startTunnelRuntime(tr, cfg, peersByID, baseDeps); err != nil {
			errs = append(errs, err)
		}
	}
	for _, old := range toStop {
		old.stopServicesAndLinks()
	}
	if n.acceptor != nil {
		for _, tid := range toRevoke {
			n.acceptor.RevokeTunnel("", tid)
			if n.svcHealth != nil {
				n.svcHealth.PurgeTunnel(tid)
			}
			n.hystMu.Lock()
			for scope := range n.hysteresis {
				if scope.tunnel == tid {
					delete(n.hysteresis, scope)
				}
			}
			n.hystMu.Unlock()
		}
	}
	return errors.Join(errs...)
}

func (n *Node) startTunnelRuntime(tr *tunnelRuntime, cfg *config.Config, peersByID map[core.NodeID]config.Peer, baseDeps linkDeps) error {
	var errs []error
	for i := range tr.cfg.Members {
		m := &tr.cfg.Members[i]
		if !m.IsEnabled() {
			continue
		}
		pid := core.NodeID(m.PeerID)
		p, ok := peersByID[pid]
		if !ok {
			continue
		}
		pub, err := config.ParsePublicKey(p.PublicKey)
		if err != nil {
			continue
		}
		// p is a value copy. Never mutate the shared peer or its source slice.
		if len(m.SourceIPs) > 0 {
			p.SourceIPs = memberSources(p.SourceIPs, m.SourceIPs)
		}
		routes, _ := routesFor(cfg, p)
		deps := baseDeps
		deps.tunnelID = tr.id
		if m.Role == "exit" && len(tr.cfg.Members) > 1 {
			deps.standbyFor = n.standbyFor
		}
		policy := m.EffectivePolicy(tr.cfg.Policy)
		if policy.TargetActiveLanes > 0 {
			deps.conn.TargetActiveLanes = policy.TargetActiveLanes
		}
		extraLanes := max(policy.TargetActiveLanes-1, 0) + policy.WarmStandbyLanes
		if policy.MaxTotalLanes > 0 {
			capExtra := max(policy.MaxTotalLanes-1, 0)
			if extraLanes > capExtra {
				extraLanes = capExtra
			}
			// Local tunnel MaxTotalLanes strictly caps global Session.StandbyPaths.
			deps.standby = extraLanes
		} else if policy.TargetActiveLanes > 0 || policy.WarmStandbyLanes > 0 {
			deps.standby = extraLanes
		}
		l := startLink(deps, p, pub, routes)
		n.mu.Lock()
		tr.links[pid] = l
		n.mu.Unlock()
	}

	// Start per-tunnel SOCKS5 and Split-DNS services.
	for i := range tr.cfg.Services {
		sv := &tr.cfg.Services[i]
		switch sv.Kind {
		case "socks5", "http_connect", "mixed":
			bind := sv.Bind
			if bind == "" {
				bind = "127.0.0.1"
			}
			ap, err := netip.ParseAddrPort(net.JoinHostPort(bind, fmt.Sprintf("%d", sv.Port)))
			if err != nil {
				errs = append(errs, fmt.Errorf("tunnel %s %s bind: %w", tr.id, sv.Kind, err))
				continue
			}
			srv, err := socks5.Listen(socks5.Config{
				Listen:         ap,
				Mode:           sv.Kind,
				Opener:         exitOpener{n: n, tunnelID: tr.id},
				UDPIdleTimeout: cfg.Session.UDPIdleTimeout.D(),
				Logger:         n.log.With("component", sv.Kind, "tunnel", tr.id),
			})
			if err != nil {
				errs = append(errs, fmt.Errorf("tunnel %s %s %s: %w", tr.id, sv.Kind, ap, err))
				continue
			}
			n.mu.Lock()
			tr.socks = append(tr.socks, srv)
			n.mu.Unlock()
		case "split_dns":
			bind := sv.Bind
			if bind == "" {
				bind = "127.0.0.1"
			}
			ap, err := netip.ParseAddrPort(net.JoinHostPort(bind, fmt.Sprintf("%d", sv.Port)))
			if err != nil {
				errs = append(errs, fmt.Errorf("tunnel %s split_dns bind: %w", tr.id, err))
				continue
			}
			sr := parseSplitRouting(cfg.SOCKS5)
			if len(sv.AllowedTargets) > 0 {
				if up, uerr := netip.ParseAddrPort(sv.AllowedTargets[0]); uerr == nil {
					sr.dnsUpstream = up
				}
			}
			ds, err := startSplitDNS(n, tr.id, ap, sr, n.log.With("component", "splitdns", "tunnel", tr.id))
			if err != nil {
				errs = append(errs, fmt.Errorf("tunnel %s split_dns %s: %w", tr.id, ap, err))
				continue
			}
			n.mu.Lock()
			tr.splitDNS = append(tr.splitDNS, ds)
			n.mu.Unlock()
		}
	}

	if err := errors.Join(errs...); err != nil {
		n.mu.Lock()
		tr.state = TunnelStateError
		tr.lastErr = err.Error()
		tr.updatedAt = time.Now()
		n.mu.Unlock()
		return err
	}
	return nil
}

// StopTunnel stops a single Tunnel independently: closes its steering ports,
// SOCKS5/Split-DNS listeners, outbound links, and inbound sessions without
// affecting any other Tunnel even on the same Peer identity pair.
func (n *Node) StopTunnel(id string) error {
	n.lifecycle.Lock()
	defer n.lifecycle.Unlock()
	tid := core.NodeID(id)
	n.mu.Lock()
	if !n.running {
		n.mu.Unlock()
		return ErrNotRunning
	}
	tr, ok := n.tunnels[tid]
	if !ok {
		n.mu.Unlock()
		return ErrTunnelNotFound
	}
	tr.enabled = false
	tr.state = TunnelStateStopped
	tr.updatedAt = time.Now()
	cfg := n.cfg
	rules := n.activeSteeringRulesLocked(cfg)
	n.mu.Unlock()

	_ = n.steering.Update(rules)
	tr.stopServicesAndLinks()
	if n.acceptor != nil {
		n.acceptor.SetAuthorize(n.runtimeAuthorizer())
		n.acceptor.RevokeTunnel("", tid)
	}
	return nil
}

// StartTunnel starts a previously stopped Tunnel independently without touching
// any other running Tunnel.
func (n *Node) StartTunnel(id string) error {
	n.lifecycle.Lock()
	defer n.lifecycle.Unlock()
	tid := core.NodeID(id)
	n.mu.Lock()
	if !n.running {
		n.mu.Unlock()
		return ErrNotRunning
	}
	tr, ok := n.tunnels[tid]
	if !ok {
		n.mu.Unlock()
		return ErrTunnelNotFound
	}
	if tr.enabled {
		n.mu.Unlock()
		return nil // idempotent
	}
	tr.enabled = true
	tr.gen++
	tr.state = TunnelStateStarting
	tr.lastErr = ""
	tr.updatedAt = time.Now()
	cfg := n.cfg
	rules := n.activeSteeringRulesLocked(cfg)
	n.mu.Unlock()

	if n.acceptor != nil {
		n.acceptor.SetAuthorize(n.runtimeAuthorizer())
	}
	peersByID := make(map[core.NodeID]config.Peer, len(cfg.Peers))
	for i := range cfg.Peers {
		peersByID[core.NodeID(cfg.Peers[i].ID)] = cfg.Peers[i]
	}
	if err := n.startTunnelRuntime(tr, cfg, peersByID, n.linkDeps(cfg)); err != nil {
		return err
	}
	return n.steering.Update(rules)
}

func (n *Node) runtimeAuthorizer() func(peer, tunnelID core.NodeID) bool {
	n.mu.RLock()
	allowed := make(map[core.NodeID]map[core.NodeID]bool, len(n.tunnels))
	for tid, tr := range n.tunnels {
		if !tr.enabled {
			continue
		}
		cp := make(map[core.NodeID]bool, len(tr.allowedMembers))
		for pid := range tr.allowedMembers {
			cp[pid] = true
		}
		allowed[tid] = cp
	}
	n.mu.RUnlock()
	return func(peer, tunnelID core.NodeID) bool {
		if tunnelID == "" {
			return true
		}
		m := allowed[tunnelID]
		return m != nil && m[peer]
	}
}

// activeSteeringRulesLocked combines legacy [steering] rules with rules from
// all currently enabled v2 [[tunnels]]. Caller holds n.mu.
func (n *Node) activeSteeringRulesLocked(c *config.Config) []steering.Rule {
	if n.externalSteering {
		return nil
	}
	out := steeringRules(c)
	for _, tr := range n.tunnels {
		if !tr.enabled {
			continue
		}
		members := make([]core.NodeID, 0, len(tr.allowedMembers))
		for pid := range tr.allowedMembers {
			members = append(members, pid)
		}
		sort.Slice(members, func(i, j int) bool { return members[i] < members[j] })
		for i := range tr.cfg.Services {
			sv := &tr.cfg.Services[i]
			if sv.Kind != "port" || sv.Direction() == "exit" {
				continue
			}
			out = append(out, PortRule(tr.id, members, sv, tr.serviceQuotas[sv.ID]))
		}
	}
	return out
}

// ReadyForTraffic allows a degraded backup, but requires at least one
// admissible member per enabled tunnel. A controller without tunnels is valid.
func (n *Node) ReadyForTraffic() bool {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if !n.running {
		return false
	}
	ts := n.tunnelsLocked()
	for i := range ts {
		t := &ts[i]
		if t.Enabled && (t.ReadyMembers == 0 || t.State == TunnelStateError || t.QuotaExceeded) {
			return false
		}
	}
	return true
}

// Tunnels returns a sorted snapshot of all configured v2 Tunnels and their real
// backend runtime states.
func (n *Node) Tunnels() []TunnelStatus {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.tunnelsLocked()
}

func (n *Node) tunnelsLocked() []TunnelStatus {
	if len(n.tunnels) == 0 {
		return nil
	}
	var inbound []session.PeerSession
	if n.acceptor != nil {
		inbound = n.acceptor.Sessions()
	}
	out := make([]TunnelStatus, 0, len(n.tunnels))
	for _, tr := range n.tunnels {
		ts := TunnelStatus{
			ID:         string(tr.id),
			Name:       tr.name,
			Enabled:    tr.enabled,
			State:      tr.state,
			Mode:       tr.cfg.Mode,
			Profile:    tr.cfg.Profile,
			Routing:    tr.cfg.Policy.Routing,
			Policy:     tr.cfg.Policy,
			Generation: tr.gen,
			QuotaBytes: uint64(tr.cfg.Policy.Quota),
			LastError:  tr.lastErr,
			UpdatedAt:  tr.updatedAt,
			Services:   slices.Clone(tr.cfg.Services),
		}
		if tr.quota != nil {
			ts.BytesUsed = tr.quota.Used()
			ts.QuotaExceeded = tr.quota.Exceeded()
		}
		readyMembers := 0
		belowTarget := false
		activeLanes := 0
		standbyLanes := 0
		for i := range tr.cfg.Members {
			m := &tr.cfg.Members[i]
			pid := core.NodeID(m.PeerID)
			ms := TunnelMemberStatus{SourceIPs: slices.Clone(m.SourceIPs),
				PeerID:   m.PeerID,
				Role:     m.Role,
				Weight:   m.Weight,
				Priority: m.Priority,
				Enabled:  m.IsEnabled(),
			}
			if mq := tr.memberQuotas[pid]; mq != nil {
				ms.BytesUsed = mq.Used()
			}
			if !ms.Enabled || !tr.enabled {
				ts.Members = append(ts.Members, ms)
				continue
			}
			var sessions []session.PeerSession
			if l := tr.links[pid]; l != nil {
				if s := l.session(); s != nil && live(s) {
					sessions = append(sessions, s)
				}
			}
			for _, s := range inbound {
				if s.Peer() == pid && s.TunnelID() == tr.id && live(s) {
					sessions = append(sessions, s)
				}
			}
			meetsTarget := false
			for _, s := range sessions {
				st := s.Stats()
				health := laneHealth(st, m.EffectivePolicy(tr.cfg.Policy))
				ms.Ready = ms.Ready || health.ready
				meetsTarget = meetsTarget || health.onTarget
				activeLanes += health.active
				standbyLanes += health.standby
				ms.Lanes += health.active + health.standby
				for j := range st.Paths {
					p := st.Paths[j]
					ms.Paths = append(ms.Paths, TunnelPathStatus{LaneDecision: st.LaneDecision, Session: sessionKey(s), Version: s.Version(), Path: p})
				}
			}
			if q := tr.memberQuotas[pid]; q != nil && q.Exceeded() {
				ms.Ready = false
			}
			if pol := n.policies[pid]; pol != nil && pol.quota.Exceeded() {
				ms.Ready = false
			}
			if ts.QuotaExceeded {
				ms.Ready = false
			}
			if !ms.Ready || !meetsTarget {
				belowTarget = true
			}
			if ms.Ready {
				readyMembers++
			}
			ts.Members = append(ts.Members, ms)
		}
		ts.TotalMembers = len(tr.cfg.Members)
		ts.ReadyMembers = readyMembers
		ts.ActiveLanes = activeLanes
		ts.StandbyLanes = standbyLanes
		if tr.enabled && ts.State != TunnelStateError {

			switch {
			case activeLanes == 0:
				ts.State = TunnelStateStarting
			case belowTarget:
				ts.State = TunnelStateDegraded
			default:
				ts.State = TunnelStateReady
			}
		}
		out = append(out, ts)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (n *Node) tunnelOverQuota(tunnelID, peer core.NodeID) bool {
	if tunnelID == "" {
		return n.peerOverQuota(peer)
	}
	n.mu.RLock()
	tr := n.tunnels[tunnelID]
	defer n.mu.RUnlock()
	if tr == nil {
		return true
	}
	if tr.quota != nil && tr.quota.Exceeded() {
		return true
	}
	if mq := tr.memberQuotas[peer]; mq != nil && mq.Exceeded() {
		return true
	}
	pol := n.policies[peer]
	return pol != nil && pol.quota.Exceeded()
}

func (n *Node) wrapScopedStream(st session.Stream, tunnelID, peer core.NodeID) session.Stream {
	if tunnelID == "" {
		return n.wrapStream(st, peer)
	}
	n.mu.RLock()
	tr := n.tunnels[tunnelID]
	baseCtx := n.ctx
	var mq, tq *core.QuotaCounter
	var ml, tl *core.RateLimiter
	if tr != nil {
		mq, ml = tr.memberQuotas[peer], tr.memberLimiters[peer]
		tq, tl = tr.quota, tr.limiter
	}
	n.mu.RUnlock()
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	// Wrap inner peer-level limits first, then member-level, then tunnel-level.
	wrapped := n.wrapStream(st, peer)
	if tr == nil {
		return wrapped
	}
	if mq != nil || ml != nil {
		ctx, cancel := context.WithCancel(baseCtx)
		wrapped = &shapedStream{Stream: wrapped, ctx: ctx, cancel: cancel, quota: mq, limiter: ml}
	}
	if tq != nil || tl != nil {
		ctx, cancel := context.WithCancel(baseCtx)
		wrapped = &shapedStream{Stream: wrapped, ctx: ctx, cancel: cancel, quota: tq, limiter: tl}
	}
	return wrapped
}

// PortRule translates a validated service using the same policy for local and supervised sockets.
func PortRule(id core.NodeID, members []core.NodeID, sv *config.TunnelService, quota *core.QuotaCounter) steering.Rule {
	class := core.ClassTunneled
	if sv.Class == "vip" {
		class = core.ClassVIP
	}
	protos := make([]core.Proto, 0, len(sv.Protocols))
	for _, p := range sv.Protocols {
		switch p {
		case "udp":
			protos = append(protos, core.ProtoUDP)
		case "tcp":
			protos = append(protos, core.ProtoTCP)
		}
	}
	return steering.Rule{
		TunnelID:     id,
		Bind:         sv.Bind,
		Port:         sv.Port,
		Class:        class,
		Protos:       protos,
		TargetPort:   sv.TargetPort,
		Peers:        slices.Clone(members),
		QuotaBytes:   uint64(sv.Quota),
		QuotaCounter: quota,
		RateBps:      int64(sv.RateBps),
	}
}
