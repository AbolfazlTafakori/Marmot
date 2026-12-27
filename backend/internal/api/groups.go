package api

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"

	"marmot/internal/config"
)

var groupKeys = map[string]string{
	"security":          "allow_ips base_path require_totp tls_cert tls_key listen",
	"session":           "version standby_paths rotate_bytes rotate_interval resume_timeout send_buffer probe_interval udp_idle_timeout",
	"fec":               "mode data_shards max_parity_shards",
	"relay":             "allow_transit max_hops routes",
	"local":             "ipv4_pool ipv6_pool ipv6_subnet ipv6_rotation.enabled ipv6_rotation.active ipv6_rotation.epoch",
	"panel_integration": "preserve_client_ip proxy_v2_ports target_host targets",
	"socks5":            "enabled listen dns_upstream split_dns_listen direct_domains direct_cidrs direct_dns_upstream",
	"telemetry":         "log_level",
}

func mapGroup(k string) string {
	if k == "api" {
		return "security"
	}
	return k
}
func settingPlace(table map[string]any, key string) (map[string]any, string) {
	if parent, child, nested := strings.Cut(key, "."); nested {
		sub := asTable(table[parent])
		table[parent] = sub
		return sub, child
	}
	return table, key
}
func groupValues(group string, c *config.Config) map[string]any {
	b, _ := config.Marshal(c)
	doc, _ := readTree(b)
	if group == "security" {
		group = "api"
	}
	table := asTable(doc[group])
	result := map[string]any{}
	for _, name := range strings.Fields(groupKeys[mapGroup(group)]) {
		sub, k := settingPlace(table, name)
		v := sub[k]
		if v == nil {
			switch k {
			case "enabled", "allow_transit", "require_totp":
				v = false
			case "routes", "proxy_v2_ports", "ipv4_pool", "ipv6_pool", "direct_domains", "direct_cidrs", "allow_ips":
				v = []any{}
			case "targets":
				v = map[string]any{}
			default:
				v = ""
			}
		}
		result[name] = v
	}
	if group == "session" {
		for k, n := range map[string]int64{"rotate_bytes": int64(c.Session.RotateBytes), "send_buffer": int64(c.Session.SendBuffer)} {
			switch {
			case n%(1<<20) == 0:
				result[k] = fmt.Sprintf("%dMiB", n>>20)
			case n%1024 == 0:
				result[k] = fmt.Sprintf("%dKiB", n>>10)
			default:
				result[k] = fmt.Sprintf("%dB", n)
			}
		}
	}
	return result
}
func patchGroup(doc map[string]any, group string, in localEdit) error {
	section := group
	if group == "security" {
		section = "api"
	}
	table := asTable(doc[section])
	doc[section] = table
	for key, v := range in.Values {
		if key == "version" || !slices.Contains(strings.Fields(groupKeys[group]), key) {
			return badSetting("field not editable in this section")
		}
		parent, k := settingPlace(table, key)
		if v == nil {
			delete(parent, k)
			continue
		}
		parent[k] = tomlValue(v)
	}
	return nil
}
func validateGroup(group string, in localEdit, c *config.Config) error {
	switch group {
	case "relay":
		seen := map[string]bool{c.Node.ID: true}
		known := map[string]bool{}
		for pIndex := range c.Peers {
			p := &c.Peers[pIndex]
			known[p.ID] = true
		}
		for _, route := range c.Relay.Routes {
			if seen[route.Target] {
				return badSetting("duplicate or local relay target")
			}
			seen[route.Target] = true
			for _, hop := range route.Hops {
				if !known[hop] {
					return badSetting("unknown intermediate relay peer")
				}
			}
		}
	case "panel_integration":
		if c.PanelIntegration.PreserveClientIP == "proxy_v2" && !in.ConfirmProxy {
			return badSetting("confirm PROXY v2 support at the destination")
		}
	case "socks5":
		addr, err := netip.ParseAddrPort(c.SOCKS5.Listen)
		if err != nil || addr.Port() == 0 {
			return badSetting("invalid SOCKS5 address")
		}
		if !addr.Addr().Unmap().IsLoopback() && !in.ConfirmPublic {
			return badSetting("confirm public proxy exposure")
		}
	case "local":
		return localAddresses(c)
	}
	return nil
}
func localAddresses(c *config.Config) error {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return badSetting("cannot inspect local addresses")
	}
	local := map[netip.Addr]bool{}
	var networks []netip.Prefix
	for _, a := range addrs {
		p, err := netip.ParsePrefix(a.String())
		if err != nil {
			continue
		}
		local[p.Addr().Unmap()] = true
		if p.Addr().Is6() && p.Addr().IsGlobalUnicast() && p.Bits() <= 64 {
			networks = append(networks, p.Masked())
		}
	}
	subnet, _ := netip.ParsePrefix(c.Local.IPv6Subnet)
	if subnet.IsValid() && !slices.ContainsFunc(networks, func(n netip.Prefix) bool { return n.Bits() <= subnet.Bits() && n.Contains(subnet.Addr()) }) {
		return badSetting("IPv6 prefix does not belong to this server")
	}
	for _, raw := range slices.Concat(c.Local.IPv4Pool, c.Local.IPv6Pool) {
		ip, _ := netip.ParseAddr(raw)
		if !local[ip] && !subnet.Contains(ip) {
			return badSetting("source address does not belong to this server")
		}
	}
	return nil
}
