package config

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"marmot/internal/core"
)

// Tunnel is a first-class, durable routing and isolation entity with a stable
// ID independent of its display Name (Phase 03, Section 3).
type Tunnel struct {
	ID       string          `toml:"id,omitempty"`
	Name     string          `toml:"name,omitempty"`
	Enabled  *bool           `toml:"enabled,omitempty"`
	Mode     string          `toml:"mode,omitempty"`    // relay | exit | hybrid
	Profile  string          `toml:"profile,omitempty"` // stable | low_latency | bulk
	Policy   TunnelPolicy    `toml:"policy,omitempty"`
	Members  []TunnelMember  `toml:"members,omitempty"`
	Services []TunnelService `toml:"services,omitempty"`
}

// IsEnabled reports whether t is active (defaults to true when omitted).
func (t *Tunnel) IsEnabled() bool {
	return t.Enabled == nil || *t.Enabled
}

// TunnelPolicy governs routing, lane concurrency, and aggregate tunnel limits.
type TunnelPolicy struct {
	Routing           string   `toml:"routing,omitempty"` // standby | balanced | low_latency
	MinReadyLanes     int      `toml:"min_ready_lanes,omitempty"`
	AdaptiveLanes     bool     `toml:"adaptive_lanes,omitempty"`
	TargetActiveLanes int      `toml:"target_active_lanes,omitempty"`
	WarmStandbyLanes  int      `toml:"warm_standby_lanes,omitempty"`
	MaxTotalLanes     int      `toml:"max_total_lanes,omitempty"`
	Quota             ByteSize `toml:"quota,omitempty"`
	// QuotaReset restarts the usage of the tunnel, its members and services:
	// "daily", "weekly" (Saturday) or "monthly", at midnight of the server's
	// clock. Empty means the quota is for the tunnel's lifetime.
	QuotaReset          string   `toml:"quota_reset,omitempty"`
	RateBps             ByteSize `toml:"rate_bps,omitempty"`
	AllowAmbiguousRetry bool     `toml:"allow_ambiguous_retry,omitempty"`

	// With more than one exit: how long an exit may be silent before its
	// open streams are released to reconnect through another (new streams
	// move within a fraction of a second), how long a failed exit must stay
	// healthy before it leads again, and the packet loss in percent that
	// counts as failing (100 turns that off).
	FailoverAfter Duration `toml:"failover_after,omitempty"`
	FailbackAfter Duration `toml:"failback_after,omitempty"`
	FailoverLoss  int      `toml:"failover_loss,omitempty"`
}

// TunnelMember binds a Peer (from [[peers]]) to a Tunnel with tunnel-local
// role, scheduling weight, priority, and limits.
type TunnelMember struct {
	Lanes     *LaneOverride `toml:"lanes,omitempty"`
	SourceIPs []string      `toml:"source_ips,omitempty"`
	PeerID    string        `toml:"peer_id,omitempty"`
	Role      string        `toml:"role,omitempty"` // exit | entry | relay
	Weight    int           `toml:"weight,omitempty"`
	Priority  int           `toml:"priority,omitempty"`
	Quota     ByteSize      `toml:"quota,omitempty"`
	RateBps   ByteSize      `toml:"rate_bps,omitempty"`
	Enabled   *bool         `toml:"enabled,omitempty"`
}

// IsEnabled reports whether m is active (defaults to true when omitted).
func (m *TunnelMember) IsEnabled() bool {
	return m.Enabled == nil || *m.Enabled
}

// TunnelService defines one ingress/service owned by a Tunnel.
type TunnelService struct {
	ID             string   `toml:"id,omitempty"`
	Kind           string   `toml:"kind,omitempty"` // port | socks5 | http_connect | mixed | split_dns
	Bind           string   `toml:"bind,omitempty"` // empty = wildcard dual-stack; or IP
	Port           uint16   `toml:"port,omitempty"`
	TargetPort     uint16   `toml:"target_port,omitempty"`
	Protocols      []string `toml:"protocols,omitempty"` // tcp, udp
	Class          string   `toml:"class,omitempty"`     // tunneled | vip
	ProxyV2        *bool    `toml:"proxy_v2,omitempty"`
	Quota          ByteSize `toml:"quota,omitempty"`
	RateBps        ByteSize `toml:"rate_bps,omitempty"`
	AllowedTargets []string `toml:"allowed_targets,omitempty"`
}

// RelayTarget encodes a one-way loopback destination in the existing port policy.
func RelayTarget(direction string, port uint16) string {
	scheme := "peer"
	if direction == "exit" {
		scheme = "local"
	}
	return fmt.Sprintf("%s://127.0.0.1:%d", scheme, port)
}

// Direction is empty for a traditional bidirectional service.
func (sv *TunnelService) Direction() string {
	if sv.Kind != "port" || len(sv.AllowedTargets) != 1 {
		return ""
	}
	switch sv.AllowedTargets[0] {
	case RelayTarget("entry", sv.TargetPort):
		return "entry"
	case RelayTarget("exit", sv.TargetPort):
		return "exit"
	}
	return ""
}

func (c *Config) applyTunnelDefaults() {
	if c.SchemaVersion == 0 {
		if len(c.Tunnels) > 0 {
			c.SchemaVersion = 2
		} else {
			c.SchemaVersion = 1
		}
	}
	for i := range c.Tunnels {
		t := &c.Tunnels[i]
		if t.Mode == "" {
			t.Mode = "relay"
		}
		if t.Profile == "" {
			t.Profile = "stable"
		}
		if t.Policy.Routing == "" {
			switch t.Profile {
			case "low_latency":
				t.Policy.Routing = "low_latency"
			case "bulk":
				t.Policy.Routing = "balanced"
			default:
				t.Policy.Routing = "standby"
			}
		}
		setDur(&t.Policy.FailoverAfter, DefaultFailoverAfter)
		setDur(&t.Policy.FailbackAfter, DefaultFailbackAfter)
		setInt(&t.Policy.FailoverLoss, DefaultFailoverLoss)
		if t.Policy.MinReadyLanes == 0 {
			t.Policy.MinReadyLanes = 1
		}
		if t.Policy.TargetActiveLanes == 0 {
			t.Policy.TargetActiveLanes = 1
		}
		if t.Policy.MaxTotalLanes == 0 {
			t.Policy.MaxTotalLanes = max(t.Policy.TargetActiveLanes+t.Policy.WarmStandbyLanes, 2)
		}
		for j := range t.Members {
			m := &t.Members[j]
			if m.Role == "" {
				m.Role = "exit"
			}
			setInt(&m.Weight, DefaultPeerWeight)
		}
		for j := range t.Services {
			sv := &t.Services[j]
			if sv.Kind == "" {
				sv.Kind = "port"
			}
			if sv.Class == "" {
				sv.Class = "tunneled"
			}
			if sv.TargetPort == 0 && sv.Kind == "port" {
				sv.TargetPort = sv.Port
			}
			if len(sv.Protocols) == 0 {
				switch sv.Kind {
				case "socks5", "mixed":
					sv.Protocols = []string{"tcp", "udp"}
				case "split_dns":
					sv.Protocols = []string{"udp"}
				default:
					sv.Protocols = []string{"tcp"}
				}
			}
		}
	}
}

type bindOwner struct {
	addr     netip.Addr // invalid => wildcard dual-stack
	wildcard bool
	v4Wild   bool
	v6Wild   bool
	proto    string
	port     uint16
	owner    string
}

func parseBindOwner(bind, proto string, port uint16, owner string) (bindOwner, error) {
	b := strings.TrimSpace(bind)
	bo := bindOwner{proto: proto, port: port, owner: owner}
	if b == "" || b == "*" {
		bo.wildcard = true
		return bo, nil
	}
	ip, err := netip.ParseAddr(b)
	if err != nil {
		return bo, fmt.Errorf("invalid bind IP %q: %w", bind, err)
	}
	ip = ip.Unmap()
	bo.addr = ip
	if ip.IsUnspecified() {
		if ip.Is4() {
			bo.v4Wild = true
		} else {
			bo.v6Wild = true
		}
	}
	return bo, nil
}

// bindConflicts reports whether a and b cannot safely share the same host socket
// space (wildcard vs specific, dual-stack wildcard vs IPv4/IPv6, or exact match).
func bindConflicts(a, b bindOwner) bool {
	if a.port != b.port || a.proto != b.proto {
		return false
	}
	if a.wildcard || b.wildcard {
		return true
	}
	if a.v4Wild && (b.v4Wild || b.v6Wild || (b.addr.IsValid() && b.addr.Is4())) {
		return true
	}
	if b.v4Wild && (a.v4Wild || a.v6Wild || (a.addr.IsValid() && a.addr.Is4())) {
		return true
	}
	if a.v6Wild && (b.v6Wild || b.v4Wild || (b.addr.IsValid() && b.addr.Is6())) {
		return true
	}
	if b.v6Wild && (a.v6Wild || a.v4Wild || (a.addr.IsValid() && a.addr.Is6())) {
		return true
	}
	return a.addr.IsValid() && b.addr.IsValid() && a.addr == b.addr
}

func (c *Config) validateTunnels(is *issues, legacyUser map[uint16]bool) {
	if c.SchemaVersion != 1 && c.SchemaVersion != 2 {
		is.errf("schema_version", "must be 1 or 2 (got %d)", c.SchemaVersion)
	}
	if len(c.Tunnels) == 0 {
		return
	}

	peerIDs := make(map[string]bool, len(c.Peers))
	for i := range c.Peers {
		peerIDs[c.Peers[i].ID] = true
	}
	protected := make(map[uint16]bool, len(c.Steering.ProtectedPorts))
	for _, p := range c.Steering.ProtectedPorts {
		protected[p] = true
	}
	reserved := c.reservedBinds(legacyUser)
	seenTunnels := make(map[string]bool, len(c.Tunnels))
	claimed := make([]bindOwner, 0, len(c.Tunnels)*2)

	for i := range c.Tunnels {
		t := &c.Tunnels[i]
		tp := fmt.Sprintf("tunnels[%d]", i)
		if _, err := core.ParseNodeID(t.ID); err != nil {
			is.errf(tp+".id", "%v", err)
		} else if seenTunnels[t.ID] {
			is.errf(tp+".id", "duplicate tunnel id %q", t.ID)
		} else {
			seenTunnels[t.ID] = true
		}
		t.validatePolicy(is, tp)
		t.validateMembers(is, tp, peerIDs)
		seenServices := make(map[string]bool, len(t.Services))
		for j := range t.Services {
			sv := &t.Services[j]
			sp := fmt.Sprintf("%s.services[%d]", tp, j)
			switch {
			case sv.ID == "":
				is.errf(sp+".id", "required")
			case seenServices[sv.ID]:
				is.errf(sp+".id", "duplicate service id %q in tunnel %q", sv.ID, t.ID)
			default:
				seenServices[sv.ID] = true
			}
			c.validateService(is, sp, t, sv, protected)
			if t.IsEnabled() && sv.Port != 0 && sv.Direction() != "exit" {
				claimed = claimBinds(is, sp, t, sv, reserved, claimed)
			}
		}
	}
}

// reservedBinds lists what the node itself listens on: the API and metrics,
// the legacy user ports and the inter-node listeners.
func (c *Config) reservedBinds(legacyUser map[uint16]bool) []bindOwner {
	reserved := make([]bindOwner, 0, len(legacyUser)*2+len(c.TransportListen)*2+4)
	if _, portStr, err := net.SplitHostPort(c.API.Listen); err == nil {
		if p, ok := parsePort(portStr); ok {
			reserved = append(reserved, bindOwner{wildcard: true, proto: "tcp", port: p, owner: "api.listen"})
		}
	}
	if c.Telemetry.MetricsListen != "" {
		if _, portStr, err := net.SplitHostPort(c.Telemetry.MetricsListen); err == nil {
			if p, ok := parsePort(portStr); ok {
				reserved = append(reserved, bindOwner{wildcard: true, proto: "tcp", port: p, owner: "telemetry.metrics_listen"})
			}
		}
	}
	for p := range legacyUser {
		protos := c.Steering.Protocols
		if override, ok := c.Steering.PortProtocols[fmt.Sprintf("%d", p)]; ok && len(override) > 0 {
			protos = override
		}
		for _, pr := range protos {
			reserved = append(reserved, bindOwner{wildcard: true, proto: pr, port: p, owner: fmt.Sprintf("steering.port.%d", p)})
		}
	}
	for _, tl := range c.TransportListen {
		proto := "tcp"
		if strings.HasPrefix(tl.Transport, "raw-") {
			continue // like icmp, no port
		}
		switch tl.Transport {
		case "masque", "quic", "quicv2", "managed-udp", "udp", "kcp", "dns":
			proto = "udp"
		case "icmp":
			continue // its port is only a label inside the packets
		}
		if tl.Port > 0 {
			reserved = append(reserved, bindOwner{wildcard: true, proto: proto, port: tl.Port, owner: "transport_listen." + tl.Transport})
		}
		if tl.PortRange.Lo > 0 && tl.PortRange.Hi >= tl.PortRange.Lo {
			for p := tl.PortRange.Lo; p <= tl.PortRange.Hi; p++ {
				reserved = append(reserved, bindOwner{wildcard: true, proto: proto, port: p, owner: "transport_listen." + tl.Transport})
			}
		}
	}
	return reserved
}

func (t *Tunnel) validatePolicy(is *issues, tp string) {
	if !oneOf(t.Mode, "relay", "exit", "hybrid") {
		is.errf(tp+".mode", "must be relay, exit or hybrid")
	}
	if !oneOf(t.Profile, "stable", "low_latency", "bulk") {
		is.errf(tp+".profile", "must be stable, low_latency or bulk")
	}
	if !oneOf(t.Policy.Routing, "standby", "balanced", "low_latency") {
		is.errf(tp+".policy.routing", "must be standby, balanced or low_latency")
	}
	if d := t.Policy.FailoverAfter.D(); d < time.Second || d > time.Hour {
		is.errf(tp+".policy.failover_after", "must be 1s..1h")
	}
	if d := t.Policy.FailbackAfter.D(); d < time.Second || d > time.Hour {
		is.errf(tp+".policy.failback_after", "must be 1s..1h")
	}
	if t.Policy.FailoverLoss < 1 || t.Policy.FailoverLoss > 100 {
		is.errf(tp+".policy.failover_loss", "must be 1..100")
	}
	if t.Policy.MinReadyLanes < 1 {
		is.errf(tp+".policy.min_ready_lanes", "must be >= 1")
	}
	if t.Policy.TargetActiveLanes < t.Policy.MinReadyLanes {
		is.errf(tp+".policy.target_active_lanes", "must be >= min_ready_lanes")
	}
	if t.Policy.WarmStandbyLanes < 0 {
		is.errf(tp+".policy.warm_standby_lanes", "must be non-negative")
	}
	if t.Policy.MaxTotalLanes < t.Policy.TargetActiveLanes+t.Policy.WarmStandbyLanes {
		is.errf(tp+".policy.max_total_lanes", "must be >= target_active_lanes + warm_standby_lanes")
	}
	if !oneOf(t.Policy.QuotaReset, "", "daily", "weekly", "monthly") {
		is.errf(tp+".policy.quota_reset", "must be daily, weekly, monthly or empty")
	}
	if t.Policy.Quota < 0 {
		is.errf(tp+".policy.quota", "must be non-negative")
	}
	if t.Policy.RateBps < 0 {
		is.errf(tp+".policy.rate_bps", "must be non-negative")
	}
}

// validateMembers: deleting the last member must NEVER implicitly mean
// "allow all".
func (t *Tunnel) validateMembers(is *issues, tp string, peerIDs map[string]bool) {
	enabledMembers := 0
	seenMembers := make(map[string]bool, len(t.Members))
	for j := range t.Members {
		m := &t.Members[j]
		mp := fmt.Sprintf("%s.members[%d]", tp, j)
		validateSourceIPs(is, mp, m.SourceIPs)
		if m.Lanes != nil && !m.Lanes.Valid() {
			is.errf(mp+".lanes", "invalid member lane policy")
		}
		switch {
		case m.PeerID == "":
			is.errf(mp+".peer_id", "required")
		case !peerIDs[m.PeerID]:
			is.errf(mp+".peer_id", "unknown peer %q", m.PeerID)
		case seenMembers[m.PeerID]:
			is.errf(mp+".peer_id", "duplicate member %q in tunnel %q", m.PeerID, t.ID)
		default:
			seenMembers[m.PeerID] = true
		}
		if !oneOf(m.Role, "exit", "entry", "relay") {
			is.errf(mp+".role", "must be exit, entry or relay")
		}
		if m.Weight < 0 {
			is.errf(mp+".weight", "must be non-negative")
		}
		if m.Quota < 0 {
			is.errf(mp+".quota", "must be non-negative")
		}
		if m.RateBps < 0 {
			is.errf(mp+".rate_bps", "must be non-negative")
		}
		if m.IsEnabled() {
			enabledMembers++
		}
	}
	if t.IsEnabled() && enabledMembers == 0 {
		is.errf(tp+".members", "enabled tunnel %q must declare at least one enabled member (empty members never means allow-all)", t.ID)
	}
}

func (c *Config) validateService(is *issues, sp string, t *Tunnel, sv *TunnelService, protected map[uint16]bool) {
	if !oneOf(sv.Kind, "port", "socks5", "http_connect", "mixed", "split_dns") {
		is.errf(sp+".kind", "must be port, socks5, http_connect, mixed or split_dns")
	}
	if !oneOf(sv.Class, "tunneled", "vip") {
		is.errf(sp+".class", "must be tunneled or vip")
	}
	if sv.Port == 0 {
		is.errf(sp+".port", "port 0 is not allowed")
	}
	c.validateRelay(is, sp, t, sv, protected)
	if sv.Direction() != "exit" && protected[sv.Port] {
		is.errf(sp+".port", "port %d is protected (SSH or management) and can never be bound by a tunnel", sv.Port)
	}
	if sv.Kind == "port" && sv.TargetPort == 0 {
		is.errf(sp+".target_port", "target_port 0 is not allowed")
	}
	validateProxyService(is, sp, sv)
	validateProtocols(is, sp+".protocols", sv.Protocols)
	if sv.Quota < 0 {
		is.errf(sp+".quota", "must be non-negative")
	}
	if sv.RateBps < 0 {
		is.errf(sp+".rate_bps", "must be non-negative")
	}
}

// validateRelay checks a service that only enters or only leaves here.
func (c *Config) validateRelay(is *issues, sp string, t *Tunnel, sv *TunnelService, protected map[uint16]bool) {
	direction := sv.Direction()
	if sv.Kind == "port" {
		for _, target := range sv.AllowedTargets {
			if (strings.HasPrefix(target, "peer://") || strings.HasPrefix(target, "local://")) && direction == "" {
				is.errf(sp+".allowed_targets", "invalid relay destination")
			}
		}
	}
	if direction != "" {
		if t.Mode != "relay" {
			is.errf(sp+".kind", "one-way services require relay mode")
		}
		for _, m := range t.Members {
			if m.Role == direction || m.Role == "relay" {
				is.errf(sp+".kind", "member role must be opposite the local service")
			}
		}
	}
	if direction == "exit" {
		if sv.Bind != "127.0.0.1" || protected[sv.TargetPort] || c.PanelIntegration.TargetHost != "127.0.0.1" && c.PanelIntegration.TargetHost != "" {
			is.errf(sp+".target_port", "local relay requires an unprotected loopback target")
		}
		for key := range c.PanelIntegration.Targets {
			if n, e := strconv.ParseUint(key, 10, 16); e == nil && n == uint64(sv.TargetPort) {
				is.errf(sp+".target_port", "redirected relay destination")
			}
		}
	}
}

// validateProxyService checks the local proxies, whose clients choose the
// destination.
func validateProxyService(is *issues, sp string, sv *TunnelService) {
	if sv.Kind == "http_connect" || sv.Kind == "mixed" {
		if sv.Bind != "" {
			addr, err := netip.ParseAddr(sv.Bind)
			if err != nil || !addr.IsLoopback() {
				is.errf(sp+".bind", "local proxy requires loopback")
			}
		}
		if !slices.Contains(sv.Protocols, "tcp") || (sv.Kind == "http_connect" && slices.Contains(sv.Protocols, "udp")) || (sv.Kind == "mixed" && !slices.Contains(sv.Protocols, "udp")) {
			is.errf(sp+".protocols", "http_connect requires TCP and mixed requires TCP and UDP")
		}
		if sv.TargetPort != 0 {
			is.errf(sp+".target_port", "proxy destinations are selected by clients")
		}
	}
}

// claimBinds reports the service's listeners that collide with the node's own
// or with those of an earlier service, and adds them to claimed.
func claimBinds(is *issues, sp string, t *Tunnel, sv *TunnelService, reserved, claimed []bindOwner) []bindOwner {
	for _, pr := range sv.Protocols {
		if !slices.Contains([]string{"tcp", "udp"}, pr) {
			continue
		}
		bo, err := parseBindOwner(sv.Bind, pr, sv.Port, fmt.Sprintf("tunnel %q service %q", t.ID, sv.ID))
		if err != nil {
			is.errf(sp+".bind", "%v", err)
			continue
		}
		for _, r := range reserved {
			if bindConflicts(bo, r) {
				is.errf(sp+".port", "listener %s/%s:%d conflicts with %s", pr, bo.bindLabel(), sv.Port, r.owner)
			}
		}
		for _, prev := range claimed {
			if bindConflicts(bo, prev) {
				is.errf(sp+".port", "listener %s/%s:%d conflicts with %s", pr, bo.bindLabel(), sv.Port, prev.owner)
			}
		}
		claimed = append(claimed, bo)
	}
	return claimed
}

func (b bindOwner) bindLabel() string {
	if b.wildcard {
		return "*"
	}
	return b.addr.String()
}

func parsePort(s string) (uint16, bool) {
	var p uint16
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n := uint32(p)*10 + uint32(s[i]-'0')
		if n > 65535 {
			return 0, false
		}
		p = uint16(n)
	}
	return p, p > 0
}
