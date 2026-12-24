package managed

import (
	"net/netip"
	"testing"

	"marmot/internal/serviceprofile"
	"marmot/internal/transport/tcp"
	"marmot/internal/transport/udp"
)

func TestManagedLinkBindings(t *testing.T) {
	for _, tc := range []struct{ family, mode string }{
		{"awg", "awg"}, {"openvpn", "openvpn-tcp"}, {"openvpn", "openvpn-udp"}, {"tun", "direct-tls"}, {"tun", "direct-masque"}, {"tun", "tun"}, {"kernel", "fou-gre"},
		{"kernel", "ipip"}, {"kernel", "gue-ipip"}, {"kernel", "gre"}, {"kernel", "xgre"}, {"kernel", "ip6gre"}, {"kernel", "sit"},
		{"awg", "wireguard"}, {"kernel", "vxlan"}, {"kernel", "geneve"}, {"kernel", "l2tpv3"}, {"kernel", "gretap"}, {"kernel", "erspan"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			unit := "marmot-" + tc.family + "@test"
			p := serviceprofile.Profile{Role: "client", Mode: tc.mode, Local: "10.1.1.1", Peer: "10.1.1.2", Addr: "192.0.2.1:443", Device: "mt1", MTU: 1150}
			if tc.mode == "tun" {
				p.Addr = "127.0.0.1:4000"
			}
			if tc.family == "kernel" {
				p.Addr = "192.0.2.1"
				p.Source = "192.0.2.2"
				switch tc.mode {
				case "gue-ipip", "fou-gre":
					p.KernelPort = 41005
				case "vxlan", "geneve", "l2tpv3":
					p.KernelPort, p.GREKey = 41005, 1
				case "xgre", "erspan":
					p.GREKey = 1
				case "ip6gre":
					p.Addr = "2001:db8::1"
					p.Source = "2001:db8::2"
				case "sit":
					p.Local = "fd11::1"
					p.Peer = "fd11::2"
				}
				p.MTU = 1400
			}
			a := adapter{tcp.Transport{}, func(string) (serviceprofile.Profile, error) { return p, nil }}
			opts := map[string]any{"profile": unit}
			dst := netip.AddrPortFrom(netip.MustParseAddr(p.Peer), 4001)
			b, err := a.resolve(opts, dst, false)
			if err != nil || b.device != "mt1" || b.local.String() != p.Local || b.addr != dst {
				t.Fatalf("%+v %v", b, err)
			}
			b, err = a.resolve(opts, netip.MustParseAddrPort("[::]:4001"), true)
			if err != nil || b.addr.Addr().String() != p.Local {
				t.Fatalf("%+v %v", b, err)
			}
			if _, err = a.resolve(opts, dst, true); err == nil {
				t.Fatal("bound peer address")
			}
			if _, err = a.resolve(opts, netip.MustParseAddrPort("192.0.2.1:4001"), false); err == nil {
				t.Fatal("used underlay")
			}
		})
	}
}
func TestManagedHelperRoles(t *testing.T) {
	t.Setenv("MARMOT_MANAGED_UNITS", "marmot-carrier@xy")
	if _, err := registered("marmot-carrier@x"); err == nil || err.Error() != "unregistered managed unit" {
		t.Fatal(err)
	}
	for _, mode := range []string{"xhttp", "vision", "shabdiz-tcp", "shabdiz-udp"} {
		for _, listen := range []bool{false, true} {
			p := serviceprofile.Profile{Mode: mode, Role: "server", Addr: "192.0.2.1:443", Peer: "127.0.0.1:4001"}
			a := adapter{load: func(string) (serviceprofile.Profile, error) { return p, nil }}
			unit := "marmot-shabdiz@test"
			if mode == "xhttp" || mode == "vision" {
				a.Transport = tcp.Transport{}
				unit = "marmot-carrier@test"
				p.ServerName = "example.org"
				p.ID = "a1234567-0000-4040-8040-a12345678901"
				if mode == "xhttp" {
					p.Path = "/test"
				}
				if !listen {
					p.Role = "client"
					p.Addr, p.Peer = p.Peer, p.Addr
				}
			} else {
				a.Transport = udp.Transport{}
				if listen {
					p.Role = "client"
				}
			}
			opts := map[string]any{"profile": unit}
			dst := netip.MustParseAddrPort("127.0.0.1:4001")
			if _, err := a.resolve(opts, dst, listen); err != nil {
				t.Fatal(mode, err)
			}
			if _, err := a.resolve(opts, dst, !listen); err == nil {
				t.Fatal(mode, "wrong role accepted")
			}
			if _, err := a.resolve(opts, netip.MustParseAddrPort("127.0.0.1:4002"), listen); err == nil {
				t.Fatal(mode, "wrong port accepted")
			}
		}
	}
}
