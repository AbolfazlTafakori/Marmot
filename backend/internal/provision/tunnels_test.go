package provision

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	"marmot/internal/config"
)

func TestMultiGroup(t *testing.T) {
	d := genDeployment(t)
	p := d.Plan
	p.Services = []FleetService{{ID: "dns", ListenPort: 32001, TargetPort: 32002, Protocol: "udp"}}
	p.Tunnels = []FleetTunnel{{ID: "blue", Routing: "balanced", Lanes: &LanePolicy{Active: 3, Warm: 1, Ready: 2}, Services: []FleetService{{ID: "app", ListenPort: 32003, TargetPort: 32002, Protocol: "tcp"}}}}
	if e := p.Validate(""); e != nil {
		t.Fatal(e)
	}
	for _, h := range d.Order() {
		raw, e := p.Config(h, d.Keys)
		if e != nil {
			t.Fatal(e)
		}
		c, e := config.Parse(raw)
		if e != nil || len(c.Config.Tunnels) != 2 || len(c.Config.Tunnels[0].Services) != 2 || !slices.Equal(c.Config.Tunnels[1].Services[0].Protocols, []string{"tcp"}) || c.Config.Tunnels[1].Policy.Routing != "balanced" {
			t.Fatal(e, string(raw))
		}
	}
	for _, fail := range []string{"", "begin", "stage", "activate", "verify", "commit"} {
		lab := &certLab{fail: fail}
		r := d.Reconfigure(t.Context(), p, lab, lab)
		if (fail == "") != (r.Stage == "ready") || fail != "" && fail != "begin" && lab.undone.Load() == 0 {
			t.Fatal(fail, r)
		}
	}
	for _, port := range []uint16{0, 7443, p.ListenPort, p.TransportPort, p.TargetPort, 32003, 32002} {
		p.Services[0].ListenPort = port
		if p.Validate("") == nil {
			t.Fatal(port)
		}
	}
	p.Services[0].ListenPort = 32001
	p.Entries = slices.Clone(p.Entries)
	p.Entries[0].SSHPort++
	if d.Plan.CanReplace(p, "") {
		t.Fatal("SSH authority changed")
	}
	p.Tunnels[0].ID = p.ID
	if p.Validate("") == nil {
		t.Fatal("duplicate tunnel")
	}
}

type orderedRemote struct {
	certLab
	listeners atomic.Int32
}

func (r *orderedRemote) Activate(ctx context.Context, h Host, op Operation) error {
	p := op.Next
	if slices.ContainsFunc(p.Exits, func(exit Host) bool { return exit.ID == h.ID }) {
		if err := r.certLab.Activate(ctx, h, op); err != nil {
			return err
		}
		r.listeners.Add(1)
		return nil
	}
	if int(r.listeners.Load()) != len(p.Exits) {
		return errors.New("entry started before all listeners")
	}
	return r.certLab.Activate(ctx, h, op)
}
func TestReconfigureStartsListenersFirst(t *testing.T) {
	d := genDeployment(t)
	p := d.Plan
	p.TargetPort++
	remote := &orderedRemote{}
	if result := d.Reconfigure(t.Context(), p, remote, remote); result.Stage != "ready" {
		t.Fatal(result)
	}
}

func TestOmitPrimaryRetainsExplicitTunnel(t *testing.T) {
	d := genDeployment(t)
	p := d.Plan
	p.OmitPrimary = true
	if p.Validate("") == nil {
		t.Fatal("removed last tunnel")
	}
	p.Tunnels = []FleetTunnel{{ID: "green", Services: []FleetService{{ID: "web", ListenPort: 25001, TargetPort: 26001}}}}
	if e := p.Validate(""); e != nil || p.TunnelCount() != 1 {
		t.Fatal(e)
	}
	for _, h := range d.Order() {
		raw, e := p.Config(h, d.Keys)
		if e != nil {
			t.Fatal(e)
		}
		c, e := config.Parse(raw)
		if e != nil || len(c.Config.Tunnels) != 1 || c.Config.Tunnels[0].ID != "green" {
			t.Fatal(e)
		}
	}
	p.Tunnels[0].Services[0].ListenPort = p.TransportPort
	if p.Validate("") == nil {
		t.Fatal("transport conflict")
	}
}
