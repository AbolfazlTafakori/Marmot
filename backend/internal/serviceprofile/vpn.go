package serviceprofile

import (
	"errors"
	"net/netip"
	"strings"

	"marmot/internal/tun"
)

func (p Profile) validateVPN(name string, addr netip.AddrPort) error {
	awg := strings.HasPrefix(name, "marmot-awg@")
	if (awg && p.Mode != "awg") || (!awg && p.Mode != "openvpn-udp" && p.Mode != "openvpn-tcp") {
		return errors.New("wrong VPN mode")
	}
	if p.ID != "" || p.Path != "" || p.ServerName != "" {
		return errors.New("unexpected VPN fields")
	}
	local, _ := netip.ParseAddr(p.Local)
	peer, _ := netip.ParseAddr(p.Peer)
	if err := tun.Validate(p.Device, local, peer, p.MTU); err != nil {
		return err
	}
	if addr.Addr() == peer || addr.Addr() == local {
		return errors.New("underlay cannot be a tunnel endpoint")
	}
	if p.Role == "client" && !addr.Addr().IsGlobalUnicast() {
		return errors.New("client requires a unicast server endpoint")
	}
	if awg && p.Role == "server" && addr.Addr() != netip.IPv4Unspecified() {
		return errors.New("AWG uses a wildcard UDP port, use 0.0.0.0:port")
	}
	if !awg && !local.Is4() {
		return errors.New("OpenVPN requires private IPv4 link addresses")
	}
	if p.Keepalive < 0 || p.Keepalive > 65535 || p.Keepalive != 0 && (!awg || p.Role != "client") || p.TLSCrypt && awg || p.PSK && !awg {
		return errors.New("invalid VPN options")
	}
	if p.Source != "" {
		source, err := netip.ParseAddr(p.Source)
		if err != nil || awg || p.Role != "client" || !source.IsGlobalUnicast() || source.Is4In6() || source.Zone() != "" || source.BitLen() != addr.Addr().BitLen() || source == local || source == peer || source == addr.Addr() {
			return errors.New("invalid OpenVPN source address")
		}
	}
	routes, err := tun.ParseRoutes(local, peer, p.Near, p.Far)
	if err != nil {
		return err
	}
	for _, prefix := range routes.Remote() {
		if prefix.Contains(addr.Addr()) {
			return errors.New("remote subnet contains VPN endpoint")
		}
	}
	return nil
}

// VPNRoutes returns the validated routes for a managed VPN.
func (p Profile) VPNRoutes() (tun.Routes, error) {
	return tun.ParseRoutes(netip.MustParseAddr(p.Local), netip.MustParseAddr(p.Peer), p.Near, p.Far)
}
