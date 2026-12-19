package main

import (
	"strings"
	"testing"

	"marmot/internal/serviceprofile"
)

func TestVPN(t *testing.T) {
	p := serviceprofile.Profile{Mode: "awg", Role: "client", Addr: "192.0.2.1:1194", Device: "mt1", Local: "10.77.0.1", Peer: "10.77.0.2", MTU: 1400}
	const a = "marmot-awg@link"
	const o = "marmot-openvpn@link"
	if p.Validate(a) != nil || p.Validate(o) == nil {
		t.Fatal("family")
	}
	p.Role = "server"
	if p.Validate(a) == nil {
		t.Fatal("specific bind")
	}
	p.Addr = "0.0.0.0:1194"
	if p.Validate(a) != nil {
		t.Fatal("wildcard")
	}
	p.Mode = "openvpn-tcp"
	if p.Validate(o) != nil || p.Validate(a) == nil {
		t.Fatal("mode")
	}
	args := openVPNArgs(p, "/")
	s := strings.Join(args, " ")
	for _, want := range []string{"--proto tcp4-server", "--remote-cert-tls client", "--verify-x509-name client name", "--dh none --local 0.0.0.0 --lport 1194"} {
		if !strings.Contains(s, want) {
			t.Fatal(s)
		}
	}
	p.Role = "client"
	if p.Validate(o) == nil {
		t.Fatal("wildcard client")
	}
	p.Addr = "192.0.2.1:1194"
	p.Local, p.Peer = "fd11::1", "fd11::2"
	if p.Validate(o) == nil {
		t.Fatal("unsupported family")
	}
	p.Mode = "awg"
	if p.Validate(a) != nil {
		t.Fatal("IPv6 AWG profile")
	}

}

func TestVPNKeyAndEndpointOptions(t *testing.T) {
	p := serviceprofile.Profile{Role: "client", Mode: "awg", Device: "mt1", Local: "10.77.0.1", Peer: "10.77.0.2", MTU: 1400, Addr: "[2001:db8::1]:1194", Far: "10.8.0.0/16", Keepalive: 17, PSK: true}
	p.Mode = "openvpn-udp"
	p.Keepalive = 0
	if p.Validate("marmot-openvpn@lab") == nil {
		t.Fatal("unexpected PSK")
	}
	p.PSK = false
	p.Source = "2001:db8::2"
	if err := p.Validate("marmot-openvpn@lab"); err != nil {
		t.Fatal(err)
	}
	s := strings.Join(openVPNArgs(p, "/fixed/"), " ")
	if !strings.Contains(s, "--proto udp6") || !strings.Contains(s, "--local 2001:db8::2 --lport 0 --remote 2001:db8::1 1194") {
		t.Fatal(s)
	}
}
