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
	if p.ID != "" || p.Path != "" || p.Source != "" || p.Near != "" || p.Far != "" || p.ServerName != "" {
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
	if !awg && (!local.Is4() || !addr.Addr().Is4()) {
		return errors.New("OpenVPN point-to-point profiles require IPv4")
	}
	return nil
}
