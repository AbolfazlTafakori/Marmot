package serviceprofile

import (
	"net"
	"net/netip"
	"strconv"
)

// OpenVPNArgs builds the fixed command line for a validated VPN profile.
func OpenVPNArgs(p Profile, dir string) []string {
	a := netip.MustParseAddrPort(p.Addr)
	port := strconv.Itoa(int(a.Port()))
	family := "4"
	if a.Addr().Is6() {
		family = "6"
	}
	proto := "udp" + family
	if p.Mode == "openvpn-tcp" {
		proto = "tcp" + family + "-" + p.Role
	}
	peer := "server"
	if p.Role == "server" {
		peer = "client"
	}
	args := []string{"openvpn", "--dev", p.Device, "--dev-type", "tun", "--proto", proto,
		"--ifconfig", p.Local, p.Peer, "--tun-mtu", strconv.Itoa(p.MTU),
		"--tls-" + p.Role, "--tls-version-min", "1.2", "--ca", dir + "ca.pem", "--cert", dir + "cert.pem", "--key", dir + "key.pem",
		"--remote-cert-tls", peer, "--verify-x509-name", peer, "name", "--cipher", "AES-256-GCM",
		"--ping", "10", "--ping-restart", "60", "--auth-nocache"}
	if p.Role == "server" {
		return append(args, "--dh", "none", "--local", a.Addr().String(), "--lport", port)
	}
	if p.Source != "" {
		return append(args, "--local", p.Source, "--lport", "0", "--remote", a.Addr().String(), port)
	}
	return append(args, "--nobind", "--remote", a.Addr().String(), port)
}

// VPNCommand includes optional TLS protection and negotiated routes.
func VPNCommand(p Profile, dir string) ([]string, error) {
	args := OpenVPNArgs(p, dir)
	if p.TLSCrypt {
		args = append(args, "--tls-crypt", dir+"tls-crypt.key")
	}
	routes, err := p.VPNRoutes()
	if err != nil {
		return nil, err
	}
	for _, prefix := range routes.Remote() {
		mask := net.IP(net.CIDRMask(prefix.Bits(), 32))
		args = append(args, "--route", prefix.Addr().String(), mask.String(), p.Peer)
	}
	return args, nil
}
