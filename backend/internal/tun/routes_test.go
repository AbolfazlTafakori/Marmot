package tun

import (
	"net/netip"
	"testing"
)

func TestRoutes(t *testing.T) {
	v6, w6 := netip.MustParseAddr("fd44::1"), netip.MustParseAddr("fd44::2")
	if Validate("mt0", v6, w6, 1279) == nil || Validate("mt0", v6, w6, 1280) != nil || Validate("mt0", v6, a, 1400) == nil {
		t.Fatal("family or MTU")
	}
	for _, bad := range []string{"::/0", "fd44::/64", "fc00::/6", "fd33::1/64", "fd33::/64,fd33::/80", "10.0.0.0/8", "fd55::/64", "2001:db8::/32"} {
		if _, err := ParseRoutes(v6, w6, "fd55::/64", bad); err == nil {
			t.Fatal(bad)
		}
	}
	r, err := ParseRoutes(v6, w6, "fd55::/64", "fd66::/64")
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 48)
	buf[0] = 0x60
	buf[5] = 8
	copy(buf[8:], netip.MustParseAddr("fd55::3").AsSlice())
	copy(buf[24:], netip.MustParseAddr("fd66::4").AsSlice())
	if !packetAllowed(buf, v6, w6, r.local, r.remote) || packetAllowed(buf, w6, v6, r.remote, r.local) || valid(buf, v6, w6) || valid(buf[:39], v6, w6) {
		t.Fatal("IPv6 direction")
	}
	buf[5] = 7
	if packetAllowed(buf, v6, w6, r.local, r.remote) {
		t.Fatal("truncated packet")
	}
	r, err = ParseRoutes(a, b, "192.168.10.0/24", "172.20.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	ipv4 := packet(netip.MustParseAddr("192.168.10.2"), netip.MustParseAddr("172.20.4.2"), 60)
	if !packetAllowed(ipv4, a, b, r.local, r.remote) || packetAllowed(ipv4, b, a, r.remote, r.local) {
		t.Fatal("IPv4 direction")
	}
}
