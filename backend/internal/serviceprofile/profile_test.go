package serviceprofile

import (
	"strings"
	"testing"
)

func TestProfileLimitsAndRoles(t *testing.T) {
	const name = "marmot-carrier@edge"
	good := Profile{Mode: "xhttp", Role: "client", Addr: "127.0.0.1:8000", Peer: "192.0.2.1:443", ServerName: "example.org", ID: "a1234567-0000-4040-8040-a12345678901", Path: "/example"}
	if err := good.Validate(name); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Profile){
		func(p *Profile) { p.Addr = "0.0.0.0:8000" },
		func(p *Profile) { p.Role = "server" },
		func(p *Profile) { p.Path = "/../foo" },
		func(p *Profile) { p.Source = "fd44::1" },
		func(p *Profile) { p.ID = "" },
		func(p *Profile) { p.Mode = "vision" },
	} {
		p := good
		change(&p)
		if p.Validate(name) == nil {
			t.Fatal("invalid carrier accepted")
		}
	}
	for _, raw := range []string{"{}{}", strings.Repeat(" ", Limit+1) + "{}", "{\"command\":\"bad\"}"} {
		if _, err := Read(name, strings.NewReader(raw)); err == nil {
			t.Fatal("invalid JSON accepted")
		}
	}
	if good.Validate("marmot-tun@link") == nil || good.Validate("marmot-carrier@../other") == nil {
		t.Fatal("wrong unit")
	}
}

func TestDirectProfile(t *testing.T) {
	const name = "marmot-tun@link"
	p := Profile{Mode: "direct-masque", Role: "client", Local: "10.1.1.1", Peer: "10.1.1.2", Addr: "192.0.2.1:443", Device: "mt1", MTU: 1150}
	if err := p.Validate(name); err != nil {
		t.Fatal(err)
	}
	p.MTU++
	if p.Validate(name) == nil {
		t.Fatal("oversized packet")
	}
	p.Mode = "direct-tls"
	if err := p.Validate(name); err != nil {
		t.Fatal(err)
	}
	p.Mode = "tun"
	if p.Validate(name) == nil {
		t.Fatal("external address on local TUN")
	}
}

func TestVPNOptions(t *testing.T) {
	p := Profile{Mode: "awg", Role: "client", Local: "10.1.1.1", Peer: "10.1.1.2", Addr: "192.0.2.1:443", Device: "mt1", MTU: 1400, Far: "10.9.0.0/16", Keepalive: 17}
	const a = "marmot-awg@a"
	const o = "marmot-openvpn@b"
	if err := p.Validate(a); err != nil {
		t.Fatal(err)
	}
	p.Keepalive = 65536
	if p.Validate(a) == nil {
		t.Fatal("too large")
	}
	p.Keepalive = 0
	p.TLSCrypt = true
	if p.Validate(a) == nil {
		t.Fatal("wrong option")
	}
	p.Mode = "openvpn-udp"
	p.Source = "192.0.2.2"
	if err := p.Validate(o); err != nil {
		t.Fatal(err)
	}
	p.Addr = "10.9.1.1:443"
	if p.Validate(o) == nil {
		t.Fatal("recursive route")
	}
	p.Addr = "[2001:db8::1]:443"
	if p.Validate(o) == nil {
		t.Fatal("mixed source")
	}
	p.Source = "2001:db8::2"
	if err := p.Validate(o); err != nil {
		t.Fatal(err)
	}
	p.Far = "0.0.0.0/0"
	if p.Validate(o) == nil {
		t.Fatal("default route")
	}
}

func TestDirectIPv6(t *testing.T) {
	p := Profile{Mode: "direct-masque", Role: "client", Local: "fd11::1", Peer: "fd11::2", Addr: "[2001:db8::1]:443", Device: "mt1", Far: "fd22::/64"}
	for _, mtu := range []int{1150, 1279, 1280, 1400, 1500, 1501} {
		p.MTU = mtu
		if (p.Validate("marmot-tun@link") == nil) != (mtu >= 1280 && mtu <= 1500) {
			t.Fatal(mtu)
		}
	}
	p.MTU = 1280
	for _, s := range []string{"[fd11:0::2]:443", "[fd22::7]:443"} {
		p.Addr = s
		if p.Validate("marmot-tun@link") == nil {
			t.Fatal(s)
		}
	}
}

func TestManagedKernelProfiles(t *testing.T) {
	const name = "marmot-kernel@link"
	p := Profile{Mode: "fou-gre", Role: "server", Device: "mt1", Addr: "192.0.2.1", Source: "192.0.2.2", Local: "10.1.1.1", Peer: "10.1.1.2", MTU: 1400, KernelPort: 41005, GREKey: 0xffffff}
	if err := p.Validate(name); err != nil {
		t.Fatal(err)
	}
	p.GREKey++
	if p.Validate(name) == nil {
		t.Fatal("oversized FOU key")
	}
	p.Mode = "xgre"
	if p.Validate(name) == nil {
		t.Fatal("unexpected port")
	}
	p.KernelPort = 0
	if err := p.Validate(name); err != nil {
		t.Fatal(err)
	}
	p.Mode = "ipip"
	if p.Validate(name) == nil {
		t.Fatal("unexpected key")
	}
	p.GREKey = 0
	if err := p.Validate(name); err != nil {
		t.Fatal(err)
	}
	p.Source = p.Addr
	if p.Validate(name) == nil {
		t.Fatal("underlay loop")
	}
}

func TestManagedShabdiz(t *testing.T) {
	const name = "marmot-shabdiz@pair"
	for _, mode := range []string{"shabdiz-udp", "shabdiz-tcp"} {
		p := Profile{Mode: mode, Role: "server", Addr: "0.0.0.0:24000", Peer: "127.0.0.1:22100"}
		if err := p.Validate(name); err != nil {
			t.Fatal(err)
		}
		p.Role = "client"
		if p.Validate(name) == nil {
			t.Fatal("wildcard client")
		}
		p.Addr = "192.0.2.1:24000"
		if err := p.Validate(name); err != nil {
			t.Fatal(err)
		}
		p.Peer = "192.0.2.2:53"
		if p.Validate(name) == nil {
			t.Fatal("nonlocal service")
		}
		p.Peer = "127.0.0.1:22100"
		p.Mode = "other"
		if p.Validate(name) == nil {
			t.Fatal("unregistered carrier")
		}
	}
}

func TestReverseDirectTLS(t *testing.T) {
	base := Profile{Mode: "direct-tls", Role: "server", Addr: "127.0.0.1:4000", Local: "10.0.0.1", Peer: "10.0.0.2", Device: "mt0", MTU: 1400, Reverse: true}
	// A reverse server dials, so it needs a unicast target, not a bind address.
	if base.Validate("marmot-tun@x") == nil {
		t.Fatal("reverse server accepted a loopback dial target")
	}
	base.Addr = "192.0.2.9:4000"
	if err := base.Validate("marmot-tun@x"); err != nil {
		t.Fatal(err)
	}
	// Reverse is rejected on other modes.
	for _, m := range []string{"tun", "direct-masque"} {
		p := base
		p.Mode, p.Addr = m, "127.0.0.1:4000"
		if m == "tun" {
			p.MTU = 1400
		}
		if p.Validate("marmot-tun@x") == nil {
			t.Fatalf("reverse accepted on %s", m)
		}
	}
}
