package config

import (
	"crypto/x509"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"marmot/internal/core"
	"marmot/internal/serviceprofile"
	"marmot/internal/transport"
)

// Validate checks the whole configuration and returns every issue found.
// Call ApplyDefaults first.
func (c *Config) Validate() []Issue {
	var is issues
	c.validateNode(&is)
	user := c.validateSteering(&is)
	c.validatePanel(&is)
	c.validateLocal(&is)
	c.validateSession(&is)
	c.validateTransportListen(&is, user)
	c.validatePeers(&is)
	c.validateTunnels(&is, user)
	c.validateControlPlane(&is, user)
	return is
}

func (c *Config) validateNode(is *issues) {
	if _, err := core.ParseNodeID(c.Node.ID); err != nil {
		is.errf("node.id", "%v", err)
	}
	if !oneOf(c.Node.Role, "relay", "exit", "hybrid") {
		is.errf("node.role", "must be relay, exit or hybrid")
	}
	if c.Node.IdentityKeyFile == "" {
		is.errf("node.identity_key_file", "required")
	}
}

// validateSteering returns the set of user-facing ports.
func (c *Config) validateSteering(is *issues) map[uint16]bool {
	s := &c.Steering
	user := make(map[uint16]bool)
	protected := make(map[uint16]bool)
	for _, p := range s.ProtectedPorts {
		protected[p] = true
	}
	check := func(field string, ports []uint16) {
		for i, p := range ports {
			path := fmt.Sprintf("steering.%s[%d]", field, i)
			switch {
			case p == 0:
				is.errf(path, "port 0 is not allowed")
			case user[p]:
				is.errf(path, "port %d is listed more than once", p)
			case protected[p]:
				is.errf(path, "port %d is protected (SSH or management) and can never be tunneled", p)
			}
			user[p] = true
		}
	}
	check("tunneled_ports", s.TunneledPorts)
	check("vip_control_ports", s.VIPControlPorts)
	if len(user) == 0 {
		is.warnf("steering", "no ports are tunneled; the node will only relay")
	}
	validateProtocols(is, "steering.protocols", s.Protocols)

	if s.MaxConnsPerIP < 0 {
		is.errf("steering.max_conns_per_ip", "must be non-negative")
	} else if s.MaxConnsPerIP > 0 && s.MaxConnsPerIP < 32 {
		is.warnf("steering.max_conns_per_ip", "%d is low: one browser opens dozens of connections, and mobile users share addresses", s.MaxConnsPerIP)
	}

	for k, target := range s.PortMap {
		path := "steering.port_map." + k
		validatePortKey(is, path, k, user)
		if target == 0 {
			is.errf(path, "target port 0 is not allowed")
		}
	}
	for k, protos := range s.PortProtocols {
		path := "steering.port_protocols." + k
		validatePortKey(is, path, k, user)
		validateProtocols(is, path, protos)
	}
	peerIDs := make(map[string]bool, len(c.Peers))
	for i := range c.Peers {
		peerIDs[c.Peers[i].ID] = true
	}
	for k, ids := range s.PortPeers {
		path := "steering.port_peers." + k
		validatePortKey(is, path, k, user)
		for _, id := range ids {
			if !peerIDs[id] {
				is.errf(path, "unknown peer %q", id)
			}
		}
	}
	for k, q := range s.PortQuota {
		path := "steering.port_quota." + k
		validatePortKey(is, path, k, user)
		if q < 0 {
			is.errf(path, "must be non-negative")
		}
	}
	for k, rb := range s.PortRateBps {
		path := "steering.port_rate_bps." + k
		validatePortKey(is, path, k, user)
		if rb < 0 {
			is.errf(path, "must be non-negative")
		}
	}
	return user
}

func validatePortKey(is *issues, path, key string, user map[uint16]bool) {
	p, err := strconv.ParseUint(key, 10, 16)
	if err != nil || p == 0 {
		is.errf(path, "key must be a port number")
		return
	}
	if !user[uint16(p)] {
		is.errf(path, "port %d is not a tunneled or vip port", p)
	}
}

func validateProtocols(is *issues, path string, protos []string) {
	if len(protos) == 0 {
		is.errf(path, "at least one protocol is required")
	}
	seen := map[string]bool{}
	for _, p := range protos {
		if _, err := core.ParseProto(p); err != nil {
			is.errf(path, "%v", err)
		}
		if seen[p] {
			is.errf(path, "protocol %q listed twice", p)
		}
		seen[p] = true
	}
}

func (c *Config) validatePanel(is *issues) {
	p := &c.PanelIntegration
	if !oneOf(p.PreserveClientIP, "none", "proxy_v2") {
		is.errf("panel_integration.preserve_client_ip", "must be none or proxy_v2")
	}
	if !validHost(p.TargetHost) {
		is.errf("panel_integration.target_host", "invalid host %q", p.TargetHost)
	}
	for k, targets := range p.Targets {
		path := "panel_integration.targets." + k
		if port, err := strconv.ParseUint(k, 10, 16); err != nil || port == 0 {
			is.errf(path, "the key must be a target port")
		}
		if len(targets) == 0 || len(targets) > 32 {
			is.errf(path, "needs 1 to 32 servers")
		}
		for i, t := range targets {
			host, ps, err := net.SplitHostPort(t)
			port, perr := strconv.ParseUint(ps, 10, 16)
			switch {
			case err != nil || perr != nil || port == 0 || !validHost(host):
				is.errf(path, "invalid host:port %q", t)
			case slices.Contains(targets[:i], t):
				is.errf(path, "%q listed twice", t)
			case slices.Contains(c.Steering.ProtectedPorts, uint16(port)):
				is.errf(path, "port %d is protected (SSH or management)", port)
			}
		}
	}
	c.validateAlerts(is)
	c.validateEntryFailover(is)
	if c.SOCKS5.Enabled {
		ap, err := netip.ParseAddrPort(c.SOCKS5.Listen)
		switch {
		case err != nil:
			is.errf("socks5.listen", "%v", err)
		case !ap.Addr().IsLoopback():
			is.warnf("socks5.listen", "not a loopback address: anyone who can reach %s can send traffic out through the exit; keep it on a private network", ap)
		}
	}
	if c.SOCKS5.DNSUpstream != "" {
		if _, err := netip.ParseAddrPort(c.SOCKS5.DNSUpstream); err != nil {
			is.errf("socks5.dns_upstream", "must be ip:port: %v", err)
		}
	}
	if c.SOCKS5.DirectUpstream != "" {
		if _, err := netip.ParseAddrPort(c.SOCKS5.DirectUpstream); err != nil {
			is.errf("socks5.direct_dns_upstream", "must be ip:port: %v", err)
		}
	}
	if c.SOCKS5.SplitDNSListen != "" {
		if _, err := netip.ParseAddrPort(c.SOCKS5.SplitDNSListen); err != nil {
			is.errf("socks5.split_dns_listen", "must be ip:port: %v", err)
		}
	}
	for i, cidr := range c.SOCKS5.DirectCIDRs {
		if _, err := netip.ParsePrefix(cidr); err != nil {
			is.errf(fmt.Sprintf("socks5.direct_cidrs[%d]", i), "not a CIDR prefix: %q", cidr)
		}
	}
	for i, dom := range c.SOCKS5.DirectDomains {
		clean := strings.TrimPrefix(strings.TrimSpace(dom), ".")
		if clean == "" || !validHost(clean) {
			is.errf(fmt.Sprintf("socks5.direct_domains[%d]", i), "invalid domain suffix %q", dom)
		}
	}
	if c.Node.Role == "exit" && !c.SOCKS5.Enabled {
		is.warnf("socks5.enabled", "role is exit but the SOCKS5 inbound is disabled")
	}
}

func (c *Config) validateLocal(is *issues) {
	validatePool(is, "local.ipv4_pool", c.Local.IPv4Pool)
	validatePool6(is, "local.ipv6_pool", c.Local.IPv6Pool)
	validateSubnet(is, "local.ipv6_subnet", c.Local.IPv6Subnet)
	r := c.Local.IPv6Rotation
	if r.Enabled {
		if c.Local.IPv6Subnet == "" {
			is.errf("local.ipv6_rotation", "requires local.ipv6_subnet")
		}
		if r.Active < 1 || r.Active > 64 {
			is.errf("local.ipv6_rotation.active", "must be 1..64")
		}
		if r.Epoch.D().Seconds() < 10 {
			is.errf("local.ipv6_rotation.epoch", "must be at least 10s")
		}
	}
}

func (c *Config) validateSession(is *issues) {
	s := &c.Session
	if s.Version != 1 && s.Version != 2 {
		is.errf("session.version", "must be 1 or 2")
	}
	if s.StandbyPaths < 0 || s.StandbyPaths > 8 {
		is.errf("session.standby_paths", "must be 0..8")
	}
	if s.SendBuffer < 64<<10 || s.SendBuffer > 256<<20 {
		is.errf("session.send_buffer", "must be between 64KiB and 256MiB")
	}
	if s.RotateBytes < 1<<20 {
		is.errf("session.rotate_bytes", "must be at least 1MiB")
	}
	if s.RotateInterval.D().Seconds() < 30 {
		is.errf("session.rotate_interval", "must be at least 30s")
	}
	if s.ProbeInterval.D().Milliseconds() < 100 {
		is.errf("session.probe_interval", "must be at least 100ms")
	}
	if s.ResumeTimeout.D().Seconds() < 1 {
		is.errf("session.resume_timeout", "must be at least 1s")
	}
	if !oneOf(c.FEC.Mode, "off", "fixed", "adaptive") {
		is.errf("fec.mode", "must be off, fixed or adaptive")
	}
	if c.FEC.DataShards < 1 || c.FEC.DataShards > 32 {
		is.errf("fec.data_shards", "must be 1..32")
	}
	if c.FEC.MaxParityShards < 0 || c.FEC.MaxParityShards > 16 {
		is.errf("fec.max_parity_shards", "must be 0..16")
	}
	if c.Relay.MaxHops < 0 || c.Relay.MaxHops > 4 {
		is.errf("relay.max_hops", "must be 0..4")
	}
	for i, rr := range c.Relay.Routes {
		rp := fmt.Sprintf("relay.routes[%d]", i)
		if rr.Target == "" {
			is.errf(rp+".target", "required")
		}
		if len(rr.Hops) == 0 {
			is.errf(rp+".hops", "at least one intermediate relay hop is required")
			continue
		}
		if c.Relay.MaxHops > 0 && len(rr.Hops)+1 > c.Relay.MaxHops {
			is.errf(rp+".hops", "route length %d exceeds relay.max_hops %d", len(rr.Hops)+1, c.Relay.MaxHops)
		}
		seen := map[string]bool{c.Node.ID: true, rr.Target: true}
		for j, hop := range rr.Hops {
			if hop == "" {
				is.errf(fmt.Sprintf("%s.hops[%d]", rp, j), "required")
				continue
			}
			if seen[hop] {
				is.errf(fmt.Sprintf("%s.hops[%d]", rp, j), "loop or duplicate node %q in relay route", hop)
			}
			seen[hop] = true
		}
	}
}

// MaxListenPorts bounds a port_range listener: the node binds every port
// of it (ADR-0014 §3).
const MaxListenPorts = 256

func (c *Config) validateTransportListen(is *issues, user map[uint16]bool) {
	used := make(map[uint16]string)
	for i, l := range c.TransportListen {
		path := fmt.Sprintf("transport_listen[%d]", i)
		validateWireOptions(is, path, l.Transport, l.Options)
		if serviceprofile.Managed(l.Transport) && l.Port == 0 {
			is.errf(path, "managed listener requires a fixed port")
		}
		if l.Transport == "" {
			is.errf(path+".transport", "required")
		}
		if (l.Port == 0) == l.PortRange.IsZero() {
			is.errf(path, "set exactly one of port or port_range")
			continue
		}
		lo, hi := l.Port, l.Port
		if !l.PortRange.IsZero() {
			lo, hi = l.PortRange.Lo, l.PortRange.Hi
			if int(hi)-int(lo)+1 > MaxListenPorts {
				is.errf(path+".port_range", "spans more than %d ports; the node binds each one", MaxListenPorts)
				continue
			}
		}
		for p := uint32(lo); p <= uint32(hi); p++ {
			port := uint16(p)
			if user[port] {
				is.errf(path, "port %d collides with a user-facing port", port)
			}
			if prev, ok := used[port]; ok {
				is.errf(path, "port %d already used by %s", port, prev)
			}
			used[port] = path
		}
	}
}

func (c *Config) validatePeers(is *issues) {
	seen := make(map[string]bool)
	for i := range c.Peers {
		p := &c.Peers[i]
		path := fmt.Sprintf("peers[%d]", i)
		if _, err := core.ParseNodeID(p.ID); err != nil {
			is.errf(path+".id", "%v", err)
		}
		if p.ID == c.Node.ID {
			is.errf(path+".id", "peer id equals this node's id")
		}
		if seen[p.ID] {
			is.errf(path+".id", "duplicate peer id %q", p.ID)
		}
		seen[p.ID] = true
		if IsPendingPublicKey(p.PublicKey) {
			is.warnf(path+".public_key", "peer awaits pairing public key")
		} else if err := ValidatePublicKey(p.PublicKey); err != nil {
			is.errf(path+".public_key", "%v", err)
		}
		if p.Weight < 1 || p.Weight > 100 {
			is.errf(path+".weight", "must be 1..100")
		}
		if p.Quota < 0 {
			is.errf(path+".quota", "must be non-negative")
		}
		if p.RateBps < 0 {
			is.errf(path+".rate_bps", "must be non-negative")
		}
		validateSourceIPs(is, path, p.SourceIPs)
		validatePool(is, path+".ipv4_pool", p.IPv4Pool)
		validatePool6(is, path+".ipv6_pool", p.IPv6Pool)
		validateSubnet(is, path+".ipv6_subnet", p.IPv6Subnet)
		needsPool := false
		for _, e := range p.Endpoints {
			if !serviceprofile.Managed(e.Transport) {
				needsPool = true
				break
			}
		}
		if needsPool && len(p.IPv4Pool) == 0 && len(p.IPv6Pool) == 0 && p.IPv6Subnet == "" {
			is.errf(path, "endpoints need ipv4_pool, ipv6_pool or ipv6_subnet")
		}
		for j, e := range p.Endpoints {
			validateEndpoint(is, fmt.Sprintf("%s.endpoints[%d]", path, j), e)
		}
	}
	if len(c.Peers) == 0 {
		is.warnf("peers", "no peers configured")
	}
}

func validateEndpoint(is *issues, path string, e Endpoint) {
	validateWireOptions(is, path, e.Transport, e.Options)
	if serviceprofile.Managed(e.Transport) {
		s, _ := e.Options["target"].(string)
		a, err := netip.ParseAddr(s)
		if len(e.Ports) != 1 || err != nil || a.Is4In6() || a.Zone() != "" || a.IsUnspecified() || a.IsMulticast() || e.Family == "ipv4" && !a.Is4() || e.Family == "ipv6" && !a.Is6() {
			is.errf(path, "managed endpoint requires one port and a compatible target IP")
		}
	}
	if e.Transport == "" {
		is.errf(path+".transport", "required")
	}
	if (len(e.Ports) == 0) == e.PortRange.IsZero() {
		is.errf(path, "set exactly one of ports or port_range")
	}
	for _, p := range e.Ports {
		if p == 0 {
			is.errf(path+".ports", "port 0 is not allowed")
		}
	}
	if !oneOf(e.Family, "any", "ipv4", "ipv6") {
		is.errf(path+".family", "must be any, ipv4 or ipv6")
	}
	if !oneOf(e.Direction, "outbound", "inbound", "both") {
		is.errf(path+".direction", "must be outbound, inbound or both")
	}
	if e.HopInterval != 0 {
		if e.PortRange.IsZero() {
			is.errf(path+".hop_interval", "needs port_range")
		}
		if e.HopInterval.D().Seconds() < 10 {
			is.errf(path+".hop_interval", "must be at least 10s")
		}
	}
}

// Dialed reports whether this node dials the endpoint (ADR-0017).
func (e *Endpoint) Dialed() bool { return e.Direction != "inbound" }

func (c *Config) validateControlPlane(is *issues, user map[uint16]bool) {
	checkListen := func(path, addr string) {
		_, portStr, err := net.SplitHostPort(addr)
		if err != nil {
			is.errf(path, "%v", err)
			return
		}
		port, err := strconv.ParseUint(portStr, 10, 16)
		if err != nil {
			is.errf(path, "invalid port %q", portStr)
			return
		}
		if user[uint16(port)] {
			is.errf(path, "port %d is a tunneled port; the management port must stay reachable", port)
		}
	}
	checkListen("api.listen", c.API.Listen)
	if bp := c.API.BasePath; bp != "" && bp != "/" {
		if !strings.HasPrefix(bp, "/") || strings.Contains(bp, "//") || strings.ContainsAny(bp, " ?#") {
			is.errf("api.base_path", "must start with '/' and contain no spaces, '//', '?' or '#'")
		}
		trimmed := strings.Trim(bp, "/")
		if trimmed == "api" || strings.HasPrefix(trimmed, "api/") || trimmed == "healthz" || trimmed == "readyz" {
			is.errf("api.base_path", "cannot collide with /api, /healthz or /readyz")
		}
	}
	if c.Telemetry.MetricsListen != "" {
		checkListen("telemetry.metrics_listen", c.Telemetry.MetricsListen)
	}
	if (c.API.TLSCert == "") != (c.API.TLSKey == "") {
		is.errf("api", "set both tls_cert and tls_key, or neither")
	}
	if c.API.TLSCert == "" {
		is.warnf("api", "panel is served without TLS; put it behind HTTPS")
	}
	for i, a := range c.API.AllowIPs {
		if _, err := netip.ParsePrefix(a); err != nil {
			if _, err2 := netip.ParseAddr(a); err2 != nil {
				is.errf(fmt.Sprintf("api.allow_ips[%d]", i), "not an IP or CIDR: %q", a)
			}
		}
	}
	if !oneOf(c.Telemetry.LogLevel, "debug", "info", "warn", "error") {
		is.errf("telemetry.log_level", "must be debug, info, warn or error")
	}
}

func validatePool(is *issues, path string, pool []string) {
	for i, s := range pool {
		a, err := netip.ParseAddr(s)
		if err != nil || !a.Is4() {
			is.errf(fmt.Sprintf("%s[%d]", path, i), "not an IPv4 address: %q", s)
		}
	}
}

func validatePool6(is *issues, path string, pool []string) {
	seen := map[netip.Addr]bool{}
	for i, s := range pool {
		a, err := netip.ParseAddr(s)
		if err != nil || !a.Is6() || a.Is4In6() || a.Zone() != "" {
			is.errf(fmt.Sprintf("%s[%d]", path, i), "not an IPv6 address: %q", s)
			continue
		}
		if seen[a] {
			is.errf(fmt.Sprintf("%s[%d]", path, i), "address %s listed twice", a)
		}
		seen[a] = true
	}
}

func validateSubnet(is *issues, path, s string) {
	if s == "" {
		return
	}
	p, err := netip.ParsePrefix(s)
	if err != nil || !p.Addr().Is6() || p.Addr().Is4In6() {
		is.errf(path, "not an IPv6 prefix: %q", s)
		return
	}
	if p.Bits() > 64 {
		is.errf(path, "prefix must be /64 or larger")
	}
}

func validHost(h string) bool {
	if _, err := netip.ParseAddr(h); err == nil {
		return true
	}
	if len(h) == 0 || len(h) > 253 {
		return false
	}
	for i := 0; i < len(h); i++ {
		if !hostChar(h[i]) {
			return false
		}
	}
	return true
}

func hostChar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	default:
		return c == '-' || c == '.'
	}
}

func oneOf(v string, opts ...string) bool {
	for _, o := range opts {
		if v == o {
			return true
		}
	}
	return false
}

func validateSourceIPs(is *issues, path string, ips []string) {
	seenSources := make(map[netip.Addr]bool)
	for j, raw := range ips {
		addr, err := netip.ParseAddr(raw)
		if err != nil || addr.Zone() != "" || addr.Is4In6() || (!addr.IsGlobalUnicast() && !addr.IsLoopback()) || seenSources[addr] {
			is.errf(fmt.Sprintf("%s.source_ips[%d]", path, j), "expected a unique unicast source address, got %q", raw)
			continue
		}
		seenSources[addr] = true
	}
}

func validateWireOptions(is *issues, path, name string, opts map[string]any) {
	if serviceprofile.Managed(name) {
		unit, _ := opts["profile"].(string)
		if !serviceprofile.Name.MatchString(unit) || (name == "managed-udp") != strings.HasPrefix(unit, "marmot-shabdiz@") {
			is.errf(path+".options.profile", "missing or incompatible managed profile")
		}
		for k := range opts {
			if k != "profile" && (k != "target" || strings.HasPrefix(path, "transport_listen[")) {
				is.errf(path+".options", "unsupported managed option %q", k)
			}
		}
	}
	if name == "https" || name == "http2" {
		if v, ok := opts["path"]; ok {
			p, _ := v.(string)
			if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "?#\\ \r\n") {
				is.errf(path+".options.path", "invalid HTTPS path")
			}
		}
		if v, ok := opts["sni"]; ok {
			if s, _ := v.(string); s == "" || strings.ContainsAny(s, "/\\ \r\n") {
				is.errf(path+".options.sni", "invalid server name")
			}
		}
		if v, ok := opts["ca_pem"]; ok {
			if s, valid := v.(string); !valid || !x509.NewCertPool().AppendCertsFromPEM([]byte(s)) {
				is.errf(path+".options.ca_pem", "invalid CA certificate")
			}
		}
		cleartext := false
		if v, ok := opts["tls"]; ok && v != true {
			if _, isBool := v.(bool); !isBool || name != "http2" {
				is.errf(path+".options.tls", "only http2 may run cleartext (h2c)")
			}
			cleartext = true
		}
		if strings.HasPrefix(path, "transport_listen[") && !cleartext {
			for _, k := range []string{"cert_file", "key_file"} {
				if v, _ := opts[k].(string); v == "" {
					is.errf(path+".options."+k, "required for https")
				}
			}
		}
	}
	if v, ok := opts["ignore_ping"]; ok {
		if _, valid := v.(bool); !valid || name != "icmp" || !strings.HasPrefix(path, "transport_listen[") {
			is.errf(path+".options.ignore_ping", "requires a boolean on an icmp listener")
		}
	}
	if v, ok := opts["domain"]; ok {
		if s, _ := v.(string); name != "dns" || !validZone(s) {
			is.errf(path+".options.domain", "requires a domain name on dns")
		}
	}
	if v, ok := opts["look"]; ok {
		s, _ := v.(string)
		if mask, _ := opts["mask"].(string); name != "udp" || mask == "" || !oneOf(s, UDPLooks...) {
			is.errf(path+".options.look", "requires udp with a mask, and one of %s", strings.Join(UDPLooks, ", "))
		}
	}
	if v, ok := opts["frag_sni"]; ok {
		if _, valid := v.(bool); !valid || !oneOf(name, "tls", "ws", "grpc", "cover") {
			is.errf(path+".options.frag_sni", "requires a boolean on tls, ws, grpc or cover")
		}
	}
	if v, ok := opts["kcp_fec"]; ok {
		if _, valid := v.(bool); !valid || name != "kcp" {
			is.errf(path+".options.kcp_fec", "requires a boolean on kcp")
		}
	}
	if v, ok := opts["desync"]; ok {
		s, _ := v.(string)
		mode, arg, _ := strings.Cut(s, "=")
		n, e := strconv.Atoi(arg)
		okArg := arg == "" || (e == nil && n >= 1 && n <= 16)
		if name != "faketcp" || mode != "fake-ttl" || !okArg {
			is.errf(path+".options.desync", "requires faketcp and fake-ttl or fake-ttl=N (1-16)")
		}
	}
	if v, ok := opts["chameleon"]; ok {
		if _, valid := v.(bool); !valid || name != "cover" {
			is.errf(path+".options.chameleon", "requires a boolean on cover")
		}
	}
	if v, ok := opts["kcp_obfs"]; ok {
		if s, _ := v.(string); name != "kcp" || s == "" {
			is.errf(path+".options.kcp_obfs", "requires a shared secret on kcp")
		}
	}
	if v, ok := opts["tls_record"]; ok {
		if _, valid := v.(bool); !valid || name != "tcp" || opts["mask"] == nil {
			is.errf(path+".options.tls_record", "requires a boolean on a masked tcp")
		}
	}
	if v, ok := opts["decoy_sni"]; ok {
		if s, _ := v.(string); name != "faketcp" || !validZone(s) {
			is.errf(path+".options.decoy_sni", "requires a domain name on faketcp")
		}
	}
	if v, ok := opts["text"]; ok {
		if _, valid := v.(bool); !valid || name != "tcp" || opts["mask"] == nil || opts["tls_record"] == true {
			is.errf(path+".options.text", "requires a boolean on a masked tcp without tls_record")
		}
	}
	if v, ok := opts["quic_obfs"]; ok {
		if s, _ := v.(string); (name != "quic" && name != "quicv2") || s == "" {
			is.errf(path+".options.quic_obfs", "requires a shared secret on quic or quicv2")
		}
	}
	if v, ok := opts["dscp"]; ok {
		s, _ := v.(string)
		if _, okc := transport.ParseDSCP(s); name != "udp" || !okc {
			is.errf(path+".options.dscp", "requires udp and a DSCP class (ef, cs0-cs7, af11-af43, or 0-63)")
		}
	}
	if v, ok := opts["socks"]; ok {
		s, _ := v.(string)
		_, e := netip.ParseAddrPort(s)
		if name != "tcp" || e != nil || !strings.HasPrefix(path, "peers[") {
			is.errf(path+".options.socks", "requires host:port on a tcp dialer")
		}
	}
}

// UDPLooks are the protocols the udp transport can look like.
var UDPLooks = []string{"srtp", "dtls", "wireguard", "turn", "quic", "openvpn", "gtpu", "ntp", "esp", "dnscrypt"}

// validZone reports whether s fits in the queries of the dns transport.
func validZone(s string) bool {
	if s == "" || len(s) > 200 {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 || strings.Trim(strings.ToLower(label), "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
			return false
		}
	}
	return true
}

func (c *Config) validateEntryFailover(is *issues) {
	peers, names := map[string]bool{}, map[string]bool{}
	for i := range c.Peers {
		peers[c.Peers[i].ID] = true
	}
	for i := range c.EntryFailover {
		f := &c.EntryFailover[i]
		at := fmt.Sprintf("entry_failover[%d]", i)
		if !validDNSName(f.Name) {
			is.errf(at+".name", "must be a full DNS name")
		}
		if names[strings.ToLower(f.Name)] {
			is.errf(at+".name", "duplicate name")
		}
		names[strings.ToLower(f.Name)] = true
		if (f.CloudflareZone == "") != (f.CloudflareTokenFile == "") {
			is.errf(at, "cloudflare_zone and cloudflare_token_file go together")
		}
		if f.CloudflareTokenFile == "" && f.WebhookURL == "" {
			is.errf(at, "needs Cloudflare or a webhook")
		}
		for _, u := range []struct {
			field, raw string
			schemes    []string
		}{{"cloudflare_api", f.CloudflareAPI, []string{"https", "http"}}, {"webhook_url", f.WebhookURL, []string{"https", "http"}}, {"proxy", f.Proxy, []string{"http", "socks5"}}} {
			if p, err := url.Parse(u.raw); u.raw != "" && (err != nil || p.Host == "" || !oneOf(p.Scheme, u.schemes...)) {
				is.errf(at+"."+u.field, "must be a URL with scheme %s", strings.Join(u.schemes, " or "))
			}
		}
		for field, d := range map[string]time.Duration{"after": f.After.D(), "back": f.Back.D()} {
			if d < time.Second || d > 24*time.Hour {
				is.errf(at+"."+field, "must be 1s..24h")
			}
		}
		if len(f.Entries) < 2 {
			is.errf(at+".entries", "needs at least two entries")
		}
		seen, v6 := map[netip.Addr]bool{}, false
		for j := range f.Entries {
			e := &f.Entries[j]
			ep := fmt.Sprintf("%s.entries[%d]", at, j)
			if !peers[e.PeerID] {
				is.errf(ep+".peer_id", "unknown peer %q", e.PeerID)
			}
			a, err := netip.ParseAddr(e.Address)
			if err != nil || a.Zone() != "" || !a.IsGlobalUnicast() {
				is.errf(ep+".address", "must be a public IP address")
				continue
			}
			if seen[a] {
				is.errf(ep+".address", "duplicate address")
			}
			seen[a] = true
			if j == 0 {
				v6 = a.Is6()
			} else if a.Is6() != v6 {
				is.errf(ep+".address", "all entries must be IPv4, or all IPv6")
			}
		}
	}
}

func validDNSName(s string) bool {
	if len(s) > 253 || !strings.Contains(s, ".") {
		return false
	}
	for l := range strings.SplitSeq(s, ".") {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' ||
			strings.Trim(strings.ToLower(l), "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
			return false
		}
	}
	return true
}

func (c *Config) validateAlerts(is *issues) {
	a := &c.Alerts
	if (a.TelegramTokenFile == "") != (a.TelegramChatID == 0) {
		is.errf("alerts", "telegram_token_file and telegram_chat_id go together")
	}
	if a.After < 0 {
		is.errf("alerts.after", "must be non-negative")
	}
	check := func(field, raw string, schemes ...string) {
		if raw == "" {
			return
		}
		if u, err := url.Parse(raw); err != nil || u.Host == "" || !oneOf(u.Scheme, schemes...) {
			is.errf("alerts."+field, "must be a URL with scheme %s", strings.Join(schemes, " or "))
		}
	}
	check("telegram_api", a.TelegramAPI, "https")
	check("webhook_url", a.WebhookURL, "https", "http")
	check("proxy", a.Proxy, "http", "https", "socks5")
}
