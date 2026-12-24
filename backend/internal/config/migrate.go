package config

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// ErrUnsafeDowngrade is returned when converting a v2 multi-tunnel config back
// to v1 would silently drop tunnels, widen permissions, or lose isolation.
var ErrUnsafeDowngrade = errors.New("config: unsafe downgrade from v2 to v1")

// ErrIncompleteMultiTunnelRuntime is returned in Phase 03 if an operator tries
// to activate multiple enabled tunnels sharing the same PeerID before Phase 04
// runtime session isolation is enabled.
var ErrIncompleteMultiTunnelRuntime = errors.New("config: activating multiple enabled tunnels sharing a peer requires Phase 04 runtime isolation")

// MigrationWarning describes an ambiguity or security-relevant mapping decision
// surfaced during v1 -> v2 migration preview.
type MigrationWarning struct {
	Code    string
	Message string
}

// MigrationResult holds the migrated v2 configuration and preview warnings.
type MigrationResult struct {
	Config   *Config
	Changed  bool
	Warnings []MigrationWarning
}

type portSpec struct {
	port  uint16
	class string
}

// MigrateV1ToV2 converts a legacy v1 configuration (flat [steering] + [socks5])
// into an explicit v2 configuration with durable [[tunnels]]. Re-running
// MigrateV1ToV2 on an already-migrated v2 config is a deterministic no-op
// (idempotent — never creates duplicate tunnels).
func MigrateV1ToV2(src *Config) (*MigrationResult, error) {
	if src == nil {
		return nil, errors.New("config: nil source")
	}
	c := cloneConfig(src)
	c.ApplyDefaults()

	if c.SchemaVersion == 2 && len(c.Tunnels) > 0 {
		return &MigrationResult{Config: c, Changed: false}, nil
	}

	var warnings []MigrationWarning
	allPeerIDs := make([]string, 0, len(c.Peers))
	for i := range c.Peers {
		allPeerIDs = append(allPeerIDs, c.Peers[i].ID)
	}
	sort.Strings(allPeerIDs)

	// Group legacy steering ports by their effective peer-set so ports sharing
	// the exact same peer set migrate into one deterministic tunnel.
	var allPorts []portSpec
	for _, p := range c.Steering.TunneledPorts {
		allPorts = append(allPorts, portSpec{port: p, class: "tunneled"})
	}
	for _, p := range c.Steering.VIPControlPorts {
		allPorts = append(allPorts, portSpec{port: p, class: "vip"})
	}
	sort.Slice(allPorts, func(i, j int) bool { return allPorts[i].port < allPorts[j].port })

	type group struct {
		key      string
		peers    []string
		implicit bool
		ports    []portSpec
	}
	groupsByKey := map[string]*group{}
	var groupOrder []string

	for _, ps := range allPorts {
		pk := strconv.Itoa(int(ps.port))
		explicit := c.Steering.PortPeers[pk]
		var peers []string
		implicit := false
		if len(explicit) > 0 {
			peers = slices.Clone(explicit)
			sort.Strings(peers)
		} else {
			peers = slices.Clone(allPeerIDs)
			implicit = true
		}
		key := strings.Join(peers, ",")
		g := groupsByKey[key]
		if g == nil {
			g = &group{key: key, peers: peers, implicit: implicit}
			groupsByKey[key] = g
			groupOrder = append(groupOrder, key)
		}
		g.ports = append(g.ports, ps)
	}

	var tunnels []Tunnel
	for idx, key := range groupOrder {
		g := groupsByKey[key]
		if g.implicit && len(g.peers) > 0 {
			warnings = append(warnings, MigrationWarning{
				Code:    "implicit_all_peers_expanded",
				Message: fmt.Sprintf("legacy ports %v had empty port_peers; explicitly pinned to configured peers %v", portNumbers(g.ports), g.peers),
			})
		}
		if len(g.peers) == 0 {
			warnings = append(warnings, MigrationWarning{
				Code:    "no_peers_configured",
				Message: fmt.Sprintf("legacy ports %v have no configured peers; migrated tunnel is disabled until a member is added", portNumbers(g.ports)),
			})
		}

		tid := "legacy-relay"
		tname := "Legacy Relay"
		if len(groupOrder) > 1 {
			tid = fmt.Sprintf("legacy-relay-%d", idx+1)
			tname = fmt.Sprintf("Legacy Relay %d", idx+1)
		}
		enabled := len(g.peers) > 0
		tun := Tunnel{
			ID:      tid,
			Name:    tname,
			Enabled: &enabled,
			Mode:    "relay",
			Profile: "stable",
			Policy:  TunnelPolicy{Routing: "balanced", MinReadyLanes: 1, TargetActiveLanes: 1, MaxTotalLanes: 2},
		}
		for _, pid := range g.peers {
			w := peerWeightByID(c.Peers, pid)
			tun.Members = append(tun.Members, TunnelMember{
				PeerID: pid,
				Role:   "exit",
				Weight: w,
			})
		}
		for _, ps := range g.ports {
			pk := strconv.Itoa(int(ps.port))
			target := ps.port
			if mapped, ok := c.Steering.PortMap[pk]; ok && mapped > 0 {
				target = mapped
			}
			protos := slices.Clone(c.Steering.Protocols)
			if override, ok := c.Steering.PortProtocols[pk]; ok && len(override) > 0 {
				protos = slices.Clone(override)
			}
			sv := TunnelService{
				ID:         fmt.Sprintf("port-%d", ps.port),
				Kind:       "port",
				Port:       ps.port,
				TargetPort: target,
				Protocols:  protos,
				Class:      ps.class,
				Quota:      c.Steering.PortQuota[pk],
				RateBps:    c.Steering.PortRateBps[pk],
			}
			tun.Services = append(tun.Services, sv)
		}
		tunnels = append(tunnels, tun)
	}

	if c.SOCKS5.Enabled {
		host, portStr, err := net.SplitHostPort(c.SOCKS5.Listen)
		if err != nil {
			return nil, fmt.Errorf("migrate socks5.listen: %w", err)
		}
		p, ok := parsePort(portStr)
		if !ok {
			return nil, fmt.Errorf("migrate socks5.listen: invalid port %q", portStr)
		}
		enabled := len(allPeerIDs) > 0
		exitTun := Tunnel{
			ID:      "legacy-exit",
			Name:    "Legacy Exit",
			Enabled: &enabled,
			Mode:    "exit",
			Profile: "stable",
			Policy:  TunnelPolicy{Routing: "balanced", MinReadyLanes: 1, TargetActiveLanes: 1, MaxTotalLanes: 2},
			Services: []TunnelService{{
				ID:        "socks5",
				Kind:      "socks5",
				Bind:      host,
				Port:      p,
				Protocols: []string{"tcp", "udp"},
				Class:     "tunneled",
			}},
		}
		if c.SOCKS5.SplitDNSListen != "" {
			dh, dpStr, derr := net.SplitHostPort(c.SOCKS5.SplitDNSListen)
			if derr == nil {
				if dp, ok := parsePort(dpStr); ok {
					exitTun.Services = append(exitTun.Services, TunnelService{
						ID:        "split-dns",
						Kind:      "split_dns",
						Bind:      dh,
						Port:      dp,
						Protocols: []string{"udp"},
						Class:     "tunneled",
					})
				}
			}
		}
		for _, pid := range allPeerIDs {
			exitTun.Members = append(exitTun.Members, TunnelMember{
				PeerID: pid,
				Role:   "exit",
				Weight: peerWeightByID(c.Peers, pid),
			})
		}
		tunnels = append(tunnels, exitTun)
		warnings = append(warnings, MigrationWarning{
			Code:    "legacy_exit_all_peers",
			Message: fmt.Sprintf("legacy SOCKS5 exit explicitly pinned to configured peers %v", allPeerIDs),
		})
	}

	if len(tunnels) == 0 && len(c.Peers) > 0 {
		// Receiver-only node (no steering ports, no SOCKS5): flag ambiguous legacy
		// receiver permissions so operator reviews before adopting open access.
		warnings = append(warnings, MigrationWarning{
			Code:    "receiver_only_ambiguous_allowlist",
			Message: "legacy receiver node has no explicit positive per-service port allowlist; review target permissions before enabling v2 tunnels",
		})
	}

	// Clear legacy steering port lists once migrated into [[tunnels]] so v2
	// validation does not see duplicate claims on the same ports.
	c.Steering.TunneledPorts = nil
	c.Steering.VIPControlPorts = nil
	c.Steering.PortMap = nil
	c.Steering.PortProtocols = nil
	c.Steering.PortPeers = nil
	c.Steering.PortQuota = nil
	c.Steering.PortRateBps = nil

	c.SchemaVersion = 2
	c.Tunnels = tunnels
	c.ApplyDefaults()
	if errs := filter(c.Validate(), SeverityError); len(errs) > 0 {
		return nil, &ValidationError{Issues: errs}
	}
	return &MigrationResult{Config: c, Changed: true, Warnings: warnings}, nil
}

// DowngradeV2ToV1 attempts to convert a v2 config safely back to v1.
// It refuses with ErrUnsafeDowngrade whenever v2 expresses isolation, bind
// addresses, or multi-tunnel policies that v1 would silently discard or widen.
func DowngradeV2ToV1(src *Config) (*Config, error) {
	if src == nil {
		return nil, errors.New("config: nil source")
	}
	c := cloneConfig(src)
	c.ApplyDefaults()
	if c.SchemaVersion == 1 && len(c.Tunnels) == 0 {
		return c, nil
	}

	// Check for features v1 cannot represent safely.
	enabledRelay := 0
	for i := range c.Tunnels {
		t := &c.Tunnels[i]
		if !t.IsEnabled() {
			return nil, fmt.Errorf("%w: disabled tunnel %q cannot be preserved in v1", ErrUnsafeDowngrade, t.ID)
		}
		if t.Policy.Quota > 0 || t.Policy.RateBps > 0 {
			return nil, fmt.Errorf("%w: tunnel-level limits on %q cannot be represented in v1", ErrUnsafeDowngrade, t.ID)
		}
		if t.Mode == "relay" {
			enabledRelay++
		}
		for j := range t.Services {
			sv := &t.Services[j]
			if sv.Kind == "port" && sv.Bind != "" {
				return nil, fmt.Errorf("%w: explicit bind %q on port %d cannot be represented in v1", ErrUnsafeDowngrade, sv.Bind, sv.Port)
			}
			if len(sv.AllowedTargets) > 0 {
				return nil, fmt.Errorf("%w: explicit allowed_targets on service %q would be widened in v1", ErrUnsafeDowngrade, sv.ID)
			}
		}
	}
	if enabledRelay > 1 {
		return nil, fmt.Errorf("%w: %d independent relay tunnels cannot be safely collapsed into v1", ErrUnsafeDowngrade, enabledRelay)
	}

	c.Steering.PortMap = map[string]uint16{}
	c.Steering.PortProtocols = map[string][]string{}
	c.Steering.PortPeers = map[string][]string{}
	c.Steering.PortQuota = map[string]ByteSize{}
	c.Steering.PortRateBps = map[string]ByteSize{}

	for i := range c.Tunnels {
		t := &c.Tunnels[i]
		members := make([]string, 0, len(t.Members))
		for _, m := range t.Members {
			if m.IsEnabled() {
				members = append(members, m.PeerID)
			}
		}
		for j := range t.Services {
			sv := &t.Services[j]
			if sv.Kind != "port" {
				continue
			}
			pk := strconv.Itoa(int(sv.Port))
			if sv.Class == "vip" {
				c.Steering.VIPControlPorts = append(c.Steering.VIPControlPorts, sv.Port)
			} else {
				c.Steering.TunneledPorts = append(c.Steering.TunneledPorts, sv.Port)
			}
			if sv.TargetPort != sv.Port {
				c.Steering.PortMap[pk] = sv.TargetPort
			}
			c.Steering.PortProtocols[pk] = slices.Clone(sv.Protocols)
			c.Steering.PortPeers[pk] = slices.Clone(members)
			if sv.Quota > 0 {
				c.Steering.PortQuota[pk] = sv.Quota
			}
			if sv.RateBps > 0 {
				c.Steering.PortRateBps[pk] = sv.RateBps
			}
		}
	}
	c.SchemaVersion = 1
	c.Tunnels = nil
	c.ApplyDefaults()
	if errs := filter(c.Validate(), SeverityError); len(errs) > 0 {
		return nil, &ValidationError{Issues: errs}
	}
	return c, nil
}

// CheckPhase03RuntimeSupport rejects activating multiple enabled tunnels that
// share the same PeerID before Phase 04 runtime session isolation is wired.
func CheckPhase03RuntimeSupport(c *Config) error {
	if c == nil || len(c.Tunnels) <= 1 {
		return nil
	}
	owner := map[string]string{}
	for i := range c.Tunnels {
		t := &c.Tunnels[i]
		if !t.IsEnabled() {
			continue
		}
		for _, m := range t.Members {
			if !m.IsEnabled() {
				continue
			}
			if prev, exists := owner[m.PeerID]; exists && prev != t.ID {
				return fmt.Errorf("%w: peer %q shared by tunnels %q and %q", ErrIncompleteMultiTunnelRuntime, m.PeerID, prev, t.ID)
			}
			owner[m.PeerID] = t.ID
		}
	}
	return nil
}

func portNumbers(ps []portSpec) []uint16 {
	out := make([]uint16, len(ps))
	for i, p := range ps {
		out[i] = p.port
	}
	return out
}

func peerWeightByID(peers []Peer, id string) int {
	for i := range peers {
		if peers[i].ID == id {
			return max(peers[i].Weight, 1)
		}
	}
	return 1
}

func cloneConfig(src *Config) *Config {
	cp := *src
	cp.Steering.TunneledPorts = slices.Clone(src.Steering.TunneledPorts)
	cp.Steering.VIPControlPorts = slices.Clone(src.Steering.VIPControlPorts)
	cp.Steering.Protocols = slices.Clone(src.Steering.Protocols)
	cp.Steering.ProtectedPorts = slices.Clone(src.Steering.ProtectedPorts)
	cp.Peers = slices.Clone(src.Peers)
	cp.TransportListen = slices.Clone(src.TransportListen)
	cp.Tunnels = slices.Clone(src.Tunnels)
	cp.EntryFailover = slices.Clone(src.EntryFailover)
	return &cp
}
