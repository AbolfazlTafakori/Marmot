package provision

import (
	"encoding/json"
	"fmt"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/serviceprofile"
	_ "marmot/internal/transport/cover"
	_ "marmot/internal/transport/dns"
	_ "marmot/internal/transport/grpc"
	_ "marmot/internal/transport/https"
	_ "marmot/internal/transport/kcp"
	_ "marmot/internal/transport/managed"
	_ "marmot/internal/transport/masque"
	_ "marmot/internal/transport/quic"
	_ "marmot/internal/transport/ssh"
	_ "marmot/internal/transport/ws"
	"marmot/internal/tun"
)

func v6Only(mode string) bool {
	return tun.KernelUnderlay(mode, true) && !tun.KernelUnderlay(mode, false)
}

func kernelNames() []string {
	var out []string
	for _, m := range serviceprofile.Modes() {
		if serviceprofile.FamilyFor(m) == serviceprofile.Kernel {
			out = append(out, m)
		}
	}
	return out
}

func TestEveryFleetMode(t *testing.T) {
	if len(Modes()) != 63 {
		t.Fatal(Modes())
	}
	for _, mode := range Modes() {
		t.Run(mode, func(t *testing.T) {
			p := example()
			p.Mode = mode
			p.Exits[1].IP = "198.51.100.2"
			if v6Only(mode) {
				for i := range p.Entries {
					p.Entries[i].IP = fmt.Sprintf("2001:db8:1::%d", i+1)
					p.Exits[i].IP = fmt.Sprintf("2001:db8:2::%d", i+1)
				}
			}
			if err := p.Validate("controller"); err != nil {
				t.Fatal(err)
			}
			layouts, err := p.compile()
			if err != nil {
				t.Fatal(err)
			}
			keys := map[string]string{}
			for _, h := range p.hosts() {
				id, e := crypto.GenerateIdentity()
				if e != nil {
					t.Fatal(e)
				}
				keys[h.ID] = config.FormatPublicKey(id.PublicKey())
			}
			for _, h := range p.hosts() {
				l := layouts[h.ID]
				if serviceprofile.FamilyFor(mode) == serviceprofile.Tunnel {
					want := 9000
					if mode == "direct-masque" {
						want = 1100
					}
					for _, unit := range l.units {
						var profile serviceprofile.Profile
						if err := json.Unmarshal(l.files[unit+".json"], &profile); err != nil {
							t.Fatal(err)
						}
						if profile.MTU != want {
							t.Fatalf("%s %s: MTU %d, want %d", h.ID, unit, profile.MTU, want)
						}
					}
				}
				_, err := p.render(h, keys, l)
				if err != nil {
					t.Fatal(h.ID, err)
				}
				if serviceprofile.FamilyFor(mode) != "" {
					if len(l.units) != 2 || l.admin != p.RequiresDevice() {
						t.Fatal(l.units)
					}
					if _, err = l.assets(keys); err != nil {
						t.Fatal(err)
					}
					if tun.KernelSecret(mode) {
						for _, unit := range l.units {
							if peer := string(l.files[unit+"/peer"]); peer == "" || peer == keys[h.ID] {
								t.Fatalf("%s: %s names %q as the far node", h.ID, unit, peer)
							}
						}
					}
				}
			}
		})
	}
}
func TestInvalidFleetMode(t *testing.T) {
	p := example()
	p.Mode = "gre"
	if p.Validate("test") == nil {
		t.Fatal("mixed kernel address families")
	}
	p.Mode = "managed-tcp"
	if p.Validate("test") == nil {
		t.Fatal("unbound managed adapter accepted")
	}
	p.Mode = "awg"
	p.TransportPort = 65534
	if p.Validate("test") == nil {
		t.Fatal("port wrap")
	}
}

func TestClashingKernelModes(t *testing.T) {
	p := example()
	p.Exits[1].IP = "198.51.100.2"
	p.Mode, p.ExtraModes = "sit", []string{"6to4-gre"}
	if p.Validate("controller") == nil {
		t.Fatal("two SIT devices between the same servers accepted")
	}
	p.ExtraModes = []string{"ipsec", "eoip", "6to4"}
	if err := p.Validate("controller"); err != nil {
		t.Fatal(err)
	}
}
