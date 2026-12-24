// Package config defines the marmot.toml schema, loads it strictly, applies
// defaults and validates it. A Config that passes Validate is safe to apply.
package config

// Config is the complete node configuration (marmot.toml).
type Config struct {
	SchemaVersion    int               `toml:"schema_version,omitempty"`
	Node             Node              `toml:"node,omitempty"`
	Steering         Steering          `toml:"steering,omitempty"`
	PanelIntegration PanelIntegration  `toml:"panel_integration,omitempty"`
	SOCKS5           SOCKS5            `toml:"socks5,omitempty"`
	Local            Local             `toml:"local,omitempty"`
	Session          Session           `toml:"session,omitempty"`
	FEC              FEC               `toml:"fec,omitempty"`
	Relay            Relay             `toml:"relay,omitempty"`
	TransportListen  []TransportListen `toml:"transport_listen,omitempty"`
	Peers            []Peer            `toml:"peers,omitempty"`
	Tunnels          []Tunnel          `toml:"tunnels,omitempty"`
	API              API               `toml:"api,omitempty"`
	Telemetry        Telemetry         `toml:"telemetry,omitempty"`
	Alerts           Alerts            `toml:"alerts,omitempty"`
	EntryFailover    []EntryFailover   `toml:"entry_failover,omitempty"`
}

// Node describes this node.
type Node struct {
	ID              string `toml:"id,omitempty"`
	Role            string `toml:"role,omitempty"` // relay | exit | hybrid
	IdentityKeyFile string `toml:"identity_key_file,omitempty"`
}

// Steering selects which user-facing ports Marmot binds. Ports that are not
// listed are never touched (implicit bypass).
type Steering struct {
	TunneledPorts   []uint16 `toml:"tunneled_ports,omitempty"`
	VIPControlPorts []uint16 `toml:"vip_control_ports,omitempty"`
	Protocols       []string `toml:"protocols,omitempty"`
	// ProtectedPorts can never be tunneled (SSH by default).
	ProtectedPorts []uint16 `toml:"protected_ports,omitempty"`
	// PortMap maps a user port to the target port on the receiving node.
	PortMap map[string]uint16 `toml:"port_map,omitempty"`
	// PortProtocols overrides Protocols for individual ports.
	PortProtocols map[string][]string `toml:"port_protocols,omitempty"`
	// PortPeers restricts which peers may carry a port (default: all).
	PortPeers map[string][]string `toml:"port_peers,omitempty"`
	// PortQuota limits total (in + out) bytes forwarded on a port; 0 = unlimited.
	PortQuota map[string]ByteSize `toml:"port_quota,omitempty"`
	// PortRateBps caps aggregate throughput on a port in bytes/sec; 0 = unlimited.
	PortRateBps map[string]ByteSize `toml:"port_rate_bps,omitempty"`
	// MaxConnsPerIP limits the TCP connections and UDP flows one user
	// address (an IPv6 /64) may have open over all ports; 0 = unlimited.
	MaxConnsPerIP int `toml:"max_conns_per_ip,omitempty"`
}

// PanelIntegration controls delivery on the receiving node.
type PanelIntegration struct {
	PreserveClientIP     string `toml:"preserve_client_ip,omitempty"` // none | proxy_v2
	SkipDoubleEncryption bool   `toml:"skip_double_encryption,omitempty"`
	TargetHost           string `toml:"target_host,omitempty"`
	// ProxyV2Ports limits PROXY v2 to these target ports (default: all).
	ProxyV2Ports []uint16 `toml:"proxy_v2_ports,omitempty"`
	// Targets delivers a target port to any of several "host:port"
	// servers instead of target_host. A user stays on one server while it
	// accepts connections.
	Targets map[string][]string `toml:"targets,omitempty"`
}

// Alerts sends notices about links that go down to Telegram, to a webhook,
// or both.
type Alerts struct {
	TelegramTokenFile string `toml:"telegram_token_file,omitempty"`
	TelegramChatID    int64  `toml:"telegram_chat_id,omitempty"`
	// TelegramAPI replaces https://api.telegram.org, e.g. by a mirror.
	TelegramAPI string `toml:"telegram_api,omitempty"`
	// TelegramCommands lets the chat ask for /status.
	TelegramCommands bool   `toml:"telegram_commands,omitempty"`
	WebhookURL       string `toml:"webhook_url,omitempty"`
	// Proxy is an http:// or socks5:// URL that the requests go through.
	Proxy string `toml:"proxy,omitempty"`
	// After is how long a peer must be down before anyone is told.
	After Duration `toml:"after,omitempty"`
}

// Enabled reports whether any destination is set.
func (a Alerts) Enabled() bool { return a.TelegramTokenFile != "" || a.WebhookURL != "" }

// EntryFailover keeps one DNS name on an entry server that works. It belongs
// on a single node that every listed entry tunnels to.
type EntryFailover struct {
	Name string `toml:"name"`
	// The record is changed at Cloudflare, announced to a webhook, or both.
	CloudflareZone      string `toml:"cloudflare_zone,omitempty"`
	CloudflareTokenFile string `toml:"cloudflare_token_file,omitempty"`
	CloudflareAPI       string `toml:"cloudflare_api,omitempty"` // replaces the official address
	WebhookURL          string `toml:"webhook_url,omitempty"`
	Proxy               string `toml:"proxy,omitempty"` // http:// or socks5:// URL
	// After is how long the current entry must fail before the name moves,
	// Back how long a preferred one must work before it moves back.
	After   Duration        `toml:"after,omitempty"`
	Back    Duration        `toml:"back,omitempty"`
	Entries []FailoverEntry `toml:"entries"` // in order of preference
}

// FailoverEntry is one server the name may point at.
type FailoverEntry struct {
	PeerID  string `toml:"peer_id"`
	Address string `toml:"address"`
	// CheckPort is a TCP port that must also answer at Address, 0 for none.
	CheckPort uint16 `toml:"check_port,omitempty"`
}

// SOCKS5 is the local inbound used in exit mode.
type SOCKS5 struct {
	Enabled        bool     `toml:"enabled,omitempty"`
	Listen         string   `toml:"listen,omitempty"`
	DNSUpstream    string   `toml:"dns_upstream,omitempty"`
	SplitDNSListen string   `toml:"split_dns_listen,omitempty"`
	DirectDomains  []string `toml:"direct_domains,omitempty"`
	DirectCIDRs    []string `toml:"direct_cidrs,omitempty"`
	DirectUpstream string   `toml:"direct_dns_upstream,omitempty"`
}

// Local lists addresses this node may originate paths from.
type Local struct {
	IPv4Pool     []string     `toml:"ipv4_pool,omitempty"`
	IPv6Pool     []string     `toml:"ipv6_pool,omitempty"`
	IPv6Subnet   string       `toml:"ipv6_subnet,omitempty"`
	IPv6Rotation IPv6Rotation `toml:"ipv6_rotation,omitempty"`
}

// IPv6Rotation derives a rotating set of source addresses from a /64.
type IPv6Rotation struct {
	Enabled bool     `toml:"enabled,omitempty"`
	Epoch   Duration `toml:"epoch,omitempty"`
	Active  int      `toml:"active,omitempty"`
}

// Session tunes the session layer.
type Session struct {
	// Version selects the session protocol: 2 (multipath, ADR-0013) or 1
	// (one active path). A version 2 node still talks version 1 to a peer
	// that does not offer 2.
	Version        int      `toml:"version,omitempty"`
	RotateBytes    ByteSize `toml:"rotate_bytes,omitempty"`
	RotateInterval Duration `toml:"rotate_interval,omitempty"`
	StandbyPaths   int      `toml:"standby_paths,omitempty"`
	ResumeTimeout  Duration `toml:"resume_timeout,omitempty"`
	SendBuffer     ByteSize `toml:"send_buffer,omitempty"`
	ProbeInterval  Duration `toml:"probe_interval,omitempty"`
	UDPIdleTimeout Duration `toml:"udp_idle_timeout,omitempty"`
}

// FEC configures forward error correction on datagram paths.
type FEC struct {
	Mode            string `toml:"mode,omitempty"` // off | fixed | adaptive
	DataShards      int    `toml:"data_shards,omitempty"`
	MaxParityShards int    `toml:"max_parity_shards,omitempty"`
}

// RelayRoute declares an explicit multi-hop relay path (e.g. I -> R1 -> R2 -> E)
// for reaching Target through intermediate relay Hops.
type RelayRoute struct {
	Target string   `toml:"target"`
	Hops   []string `toml:"hops"`
}

// Relay controls transit through this node.
type Relay struct {
	AllowTransit bool         `toml:"allow_transit,omitempty"`
	MaxHops      int          `toml:"max_hops,omitempty"`
	Routes       []RelayRoute `toml:"routes,omitempty"`
}

// TransportListen is an inter-node listener on this node.
type TransportListen struct {
	Transport string         `toml:"transport,omitempty"`
	Port      uint16         `toml:"port,omitempty"`
	PortRange PortRange      `toml:"port_range,omitempty"`
	Options   map[string]any `toml:"options,omitempty"`
}

// Peer is another node this node talks to.
type Peer struct {
	// SourceIPs overrides local source selection only for families listed here.
	SourceIPs  []string   `toml:"source_ips,omitempty"`
	ID         string     `toml:"id,omitempty"`
	PublicKey  string     `toml:"public_key,omitempty"`
	Weight     int        `toml:"weight,omitempty"`
	Quota      ByteSize   `toml:"quota,omitempty"`
	RateBps    ByteSize   `toml:"rate_bps,omitempty"`
	IPv4Pool   []string   `toml:"ipv4_pool,omitempty"`
	IPv6Pool   []string   `toml:"ipv6_pool,omitempty"`
	IPv6Subnet string     `toml:"ipv6_subnet,omitempty"`
	Endpoints  []Endpoint `toml:"endpoints,omitempty"`
}

// Endpoint is one way to reach a peer. A peer without endpoints, or with
// only inbound ones, is inbound-only: it dials us (ADR-0017).
type Endpoint struct {
	Transport   string         `toml:"transport,omitempty"`
	Direction   string         `toml:"direction,omitempty"` // outbound | inbound | both
	Ports       []uint16       `toml:"ports,omitempty"`
	PortRange   PortRange      `toml:"port_range,omitempty"`
	HopInterval Duration       `toml:"hop_interval,omitempty"`
	Family      string         `toml:"family,omitempty"` // any | ipv4 | ipv6
	Options     map[string]any `toml:"options,omitempty"`
}

// API is the panel / control-plane listener.
type API struct {
	Listen      string   `toml:"listen,omitempty"`
	BasePath    string   `toml:"base_path,omitempty"`
	RequireTOTP bool     `toml:"require_totp,omitempty"`
	TLSCert     string   `toml:"tls_cert,omitempty"`
	TLSKey      string   `toml:"tls_key,omitempty"`
	AllowIPs    []string `toml:"allow_ips,omitempty"`
	DataDir     string   `toml:"data_dir,omitempty"`
	WebRoot     string   `toml:"web_root,omitempty"`
}

// Telemetry configures logs and metrics.
type Telemetry struct {
	LogLevel      string `toml:"log_level,omitempty"`
	MetricsListen string `toml:"metrics_listen,omitempty"`
}
