package tun

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"strings"
)

// Routes permits only the explicitly configured networks on each side.
type Routes struct {
	local, remote []netip.Prefix
}

func parseNetworks(raw string, host netip.Addr) ([]netip.Prefix, error) {
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) > 64 {
		return nil, errors.New("too many subnets")
	}
	var out []netip.Prefix
	for _, part := range parts {
		p, err := netip.ParsePrefix(strings.TrimSpace(part))
		if err != nil || p != p.Masked() || p.Addr().BitLen() != host.BitLen() || p.Addr().Is4In6() || !privatePrefix(p) {
			return nil, errors.New("expected canonical private subnets matching link family")
		}
		out = append(out, p)
	}
	return out, nil
}

func privatePrefix(p netip.Prefix) bool {
	for _, space := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"} {
		block := netip.MustParsePrefix(space)
		if block.Contains(p.Addr()) && p.Bits() >= block.Bits() {
			return true
		}
	}
	return false
}

// ParseRoutes rejects a route that could claim the link itself, a public
// network, the default route or a subnet owned by another configured route.
func ParseRoutes(local, peer netip.Addr, near, far string) (Routes, error) {
	var r Routes
	var err error
	if r.local, err = parseNetworks(near, local); err != nil {
		return Routes{}, err
	}
	if r.remote, err = parseNetworks(far, peer); err != nil {
		return Routes{}, err
	}
	all := append([]netip.Prefix{}, r.local...)
	all = append(all, r.remote...)
	for i, p := range all {
		if p.Contains(local) || p.Contains(peer) {
			return Routes{}, errors.New("subnet overlaps point-to-point link")
		}
		for _, other := range all[:i] {
			if p.Overlaps(other) {
				return Routes{}, errors.New("overlapping subnets")
			}
		}
	}
	return r, nil
}

func permitted(ip, host netip.Addr, subnets []netip.Prefix) bool {
	if ip == host {
		return true
	}
	for _, prefix := range subnets {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func packetAllowed(b []byte, src, dst netip.Addr, from, to []netip.Prefix) bool {
	if len(b) < 20 {
		return false
	}
	var s, d netip.Addr
	switch b[0] >> 4 {
	case 4:
		if !src.Is4() || b[0]&15 < 5 || int(b[0]&15)*4 > len(b) || int(binary.BigEndian.Uint16(b[2:4])) != len(b) {
			return false
		}
		s, d = netip.AddrFrom4([4]byte(b[12:16])), netip.AddrFrom4([4]byte(b[16:20]))
	case 6:
		if !src.Is6() || len(b) < 40 || int(binary.BigEndian.Uint16(b[4:6])) != len(b)-40 {
			return false
		}
		s, d = netip.AddrFrom16([16]byte(b[8:24])), netip.AddrFrom16([16]byte(b[24:40]))
	default:
		return false
	}
	return permitted(s, src, from) && permitted(d, dst, to)
}

// Remote returns a private copy for external VPN route installation.
func (r Routes) Remote() []netip.Prefix { return append([]netip.Prefix(nil), r.remote...) }
