package config

import (
	"fmt"
	"strings"
	"testing"
)

func requireIssues(t *testing.T, c *Config, expected ...string) {
	t.Helper()
	var paths []string
	for _, i := range c.Validate() {
		paths = append(paths, i.Path)
	}
	for _, key := range expected {
		found := false
		for _, p := range paths {
			if strings.HasSuffix(p, key) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("validation omitted %s", key)
		}
	}
}

func TestPanelValidation(t *testing.T) {
	loaded, err := Parse([]byte(validTOML()))
	if err != nil {
		t.Fatal(err)
	}
	c := loaded.Config
	c.API.BasePath = "/api/console"
	c.API.TLSCert = ""
	c.API.TLSKey = "key"
	c.API.Listen = "127.0.0.1:abc"
	c.API.AllowIPs = []string{"invalid/40"}
	c.Telemetry.LogLevel = "unknown"
	c.Telemetry.MetricsListen = "invalid"
	c.PanelIntegration.PreserveClientIP = "invalid"
	c.PanelIntegration.TargetHost = "bad host"
	c.PanelIntegration.Targets = map[string][]string{"bad": nil, "443": {"invalid", "127.0.0.1:443", "127.0.0.1:443"}}
	c.EntryFailover = []EntryFailover{{Name: "-bad.name", CloudflareZone: "unpaired", Proxy: "file:/", Entries: []FailoverEntry{{Address: "127.0.0.1"}, {Address: "127.0.0.1"}, {Address: "2001:db8::1"}}}, {Name: "-bad.name"}}
	c.Alerts.TelegramChatID = 123
	c.Alerts.After = -1
	c.Alerts.WebhookURL = "invalid"
	requireIssues(t, c, "api.base_path", "api", "api.allow_ips[0]", "telemetry.log_level", "preserve_client_ip", "target_host", "alerts", "alerts.after", "alerts.webhook_url", "entries[0].address", "entries[1].address", "entries[2].address", "entries[0].peer_id")
	c.API.BasePath = "bad path"
	c.SOCKS5.Enabled = true
	c.SOCKS5.Listen = "invalid"
	c.SOCKS5.DNSUpstream = "example"
	c.SOCKS5.DirectUpstream = "example"
	c.SOCKS5.SplitDNSListen = "bad"
	c.SOCKS5.DirectCIDRs = []string{"abc"}
	c.SOCKS5.DirectDomains = []string{"invalid suffix"}
	c.Local.IPv6Rotation.Enabled = true
	c.Local.IPv6Rotation.Active = 0
	c.Local.IPv6Rotation.Epoch = 0
	c.Local.IPv6Subnet = ""
	requireIssues(t, c, "api.base_path", "socks5.listen", "dns_upstream", "direct_dns_upstream", "split_dns_listen", "direct_cidrs[0]", "direct_domains[0]", "ipv6_rotation", "ipv6_rotation.active", "ipv6_rotation.epoch")
	c.Local.IPv6Subnet = "127.0.0.1/8"
	c.SOCKS5.Listen = "0.0.0.0:1080"
	c.Session.SendBuffer = 0
	c.Session.StandbyPaths = 10
	c.Session.RotateInterval = 0
	c.Session.ProbeInterval = 0
	c.Session.ResumeTimeout = 0
	c.FEC.Mode = "bad"
	c.FEC.DataShards = 33
	c.FEC.MaxParityShards = 17
	c.Relay.MaxHops = 5
	c.Relay.Routes = []RelayRoute{{}, {Target: "test", Hops: []string{""}}}
	requireIssues(t, c, "ipv6_subnet", "socks5.listen", "standby_paths", "send_buffer", "rotate_interval", "probe_interval", "resume_timeout", "fec.mode", "data_shards", "max_parity_shards", "relay.max_hops", "routes[0].target", "routes[1].hops[0]")
}

func TestPanelInvalidPortsAndTunnels(t *testing.T) {
	loaded, err := Parse([]byte(validTOML()))
	if err != nil {
		t.Fatal(err)
	}
	c := loaded.Config
	c.Steering.MaxConnsPerIP = -1
	c.Steering.TunneledPorts = []uint16{0, 443}
	c.Steering.PortMap["bad"] = 0
	c.Steering.PortRateBps = map[string]ByteSize{"443": -1}
	c.Steering.PortQuota = map[string]ByteSize{"443": -1}
	c.Steering.PortProtocols["443"] = []string{"invalid", "tcp", "tcp"}
	c.Steering.Protocols = nil
	c.TransportListen = append(c.TransportListen, c.TransportListen[0], TransportListen{})
	p := &c.Peers[0]
	p.ID = "bad id"
	p.IPv4Pool = nil
	p.IPv6Pool = nil
	p.IPv6Subnet = ""
	p.RateBps = -1
	p.Weight = 101
	p.Quota = -1
	p.Endpoints = []Endpoint{{Family: "bad", Ports: []uint16{0}, HopInterval: 1}}
	c.Peers = append(c.Peers, *p)
	requireIssues(t, c, "max_conns_per_ip", "port_rate_bps.443", "port_quota.443", "protocols", "peers[0].weight", "peers[0].quota", "peers[0].rate_bps", "peers[1].id", "endpoints[0].transport", "endpoints[0].family", "endpoints[0].hop_interval")
	c.Steering.MaxConnsPerIP = 2
	c.SchemaVersion = 2
	c.Tunnels = []Tunnel{{ID: "invalid id", Mode: "bad", Profile: "bad", Members: []TunnelMember{{}, {PeerID: p.ID, Weight: -1, Quota: -1, RateBps: -1, Role: "bad"}, {PeerID: p.ID}}, Services: []TunnelService{{Kind: "bad", Class: "bad", Quota: -1, RateBps: -1}, {ID: "one", Kind: "http_connect", Bind: "0.0.0.0", TargetPort: 80, Port: 8080, Protocols: []string{"udp"}}, {ID: "one", Kind: "port", Port: 22}}}}
	policy := &c.Tunnels[0].Policy
	policy.WarmStandbyLanes = -1
	policy.RateBps = -1
	policy.Quota = -1
	policy.QuotaReset = "bad"
	policy.MinReadyLanes = 2
	policy.TargetActiveLanes = 1
	requireIssues(t, c, "max_conns_per_ip", "tunnels[0].mode", "policy.routing", "policy.quota_reset", "policy.rate_bps", "policy.quota", "policy.warm_standby_lanes", "policy.failover_after", "policy.failback_after", "policy.failover_loss", "members[1].weight", "members[1].role", "members[1].quota", "services[0].kind", "services[0].class", "services[1].bind", "services[2].id")
}

func TestPanelRejectsMismatchedOptions(t *testing.T) {
	for _, key := range strings.Fields("ignore_ping domain look frag_sni kcp_fec desync chameleon kcp_obfs tls_record decoy_sni text quic_obfs dscp socks path sni ca_pem tls") {
		var is issues
		validateWireOptions(&is, "peers[0]", "https", map[string]any{key: "invalid value"})
		if !strings.Contains(fmt.Sprint(is), "options."+key) {
			t.Errorf("accepted incompatible %s", key)
		}
	}
}
