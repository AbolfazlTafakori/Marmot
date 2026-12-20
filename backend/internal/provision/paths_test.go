package provision

import (
	"slices"
	"testing"

	"marmot/internal/config"
)

func TestFleetPathMatrix(t *testing.T) {
	d := genDeployment(t)
	p := d.Plan
	p.Entries = p.Entries[:1]
	p.Entries[0].DataIPs = []string{"192.0.2.41", "192.0.2.42", "2001:db8:1::10"}
	p.Exits[0].DataIPs = []string{"198.51.100.40", "198.51.100.41", "2001:db8::11"}
	p.Exits[1].Modes = []string{"tcp", "udp"}
	p.ExtraModes = []string{"https", "masque", "http2", "awg", "xhttp"}
	p.Exits[1].Lanes = &LanePolicy{Active: 3, Warm: 1, Ready: 2, Adaptive: true}
	if e := p.Validate(""); e != nil {
		t.Fatal(e)
	}
	if p.PortWidth() != 17 || !p.RequiresDevice() || !p.UsesCertificates() {
		t.Fatal(p.PortWidth())
	}
	for _, slot := range []int{0, 6} {
		layouts, e := p.compileSlot(slot)
		if e != nil {
			t.Fatal(e)
		}
		primary := layouts[p.Exits[0].ID]
		if !primary.admin || len(primary.units) != 6 || len(primary.listen) != 11 {
			t.Fatalf("units %v listeners %d admin %t", primary.units, len(primary.listen), primary.admin)
		}
		for _, mode := range []string{"https", "masque", "http2"} {
			if len(primary.files[mode+"/cert.pem"]) == 0 || len(primary.files[mode+"/key.pem"]) == 0 {
				t.Fatal(mode)
			}
		}
		for _, h := range p.hosts() {
			raw, e := p.render(h, d.Keys, layouts[h.ID])
			if e != nil {
				t.Fatal(h.ID, e)
			}
			parsed, e := config.Parse(raw)
			if e != nil {
				t.Fatal(e)
			}
			c := parsed.Config
			if h.ID == p.Entries[0].ID {
				if !slices.Equal(c.Peers[0].SourceIPs, h.DataIPs) || len(c.Peers[0].IPv4Pool) != 2 || len(c.Peers[0].IPv6Pool) != 1 || len(c.Peers[0].Endpoints) != 11 || len(c.Peers[1].Endpoints) != 2 {
					t.Fatal("inconsistent path set")
				}
				if c.Peers[0].Endpoints[0].Ports[0] != p.TransportPort+uint16(slot*17) {
					t.Fatal("overlapping generation")
				}
				policy := c.Tunnels[0].PolicyFor(p.Exits[1].ID)
				if policy.MaxTotalLanes != 4 || !policy.AdaptiveLanes || policy.MinReadyLanes != 2 {
					t.Fatal(policy)
				}
			}
		}
	}
}

func TestFleetPathsRejectInvalidBeforeInstall(t *testing.T) {
	for _, change := range []func(*Plan){
		func(p *Plan) { p.ExtraModes = []string{"tcp"} },
		func(p *Plan) { p.ExtraModes = []string{"unknown"} },
		func(p *Plan) { p.Entries[0].DataIPs = []string{"::ffff:192.0.2.1"} },
		func(p *Plan) { p.Entries[0].DataIPs = []string{p.Exits[0].IP} },
		func(p *Plan) { p.Entries[0].DataIPs = []string{"192.0.2.44", "192.0.2.44"} },
		func(p *Plan) { p.Entries[0].Modes = []string{"udp"}; p.Exits[1].Modes = []string{"tcp"} },
		func(p *Plan) {
			p.Exits[1].Lanes = &LanePolicy{Active: 1, Ready: 1}
			p.Entries[0].Lanes = &LanePolicy{Active: 4, Ready: 2}
		},
		func(p *Plan) { p.TransportPort = 65534; p.ExtraModes = []string{"https"} },
	} {
		p := example()
		change(&p)
		if p.Validate("") == nil {
			t.Fatal("invalid plan accepted", p)
		}
	}
}
