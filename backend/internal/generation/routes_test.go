package generation

import (
	"bytes"
	"net/netip"
	"testing"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/node"
)

func TestMultiServiceDispatch(t *testing.T) {
	svc := func(id string, port uint16, proto string) config.TunnelService {
		return config.TunnelService{ID: id, Kind: "port", Bind: "127.0.0.1", Port: port, TargetPort: 9000, Protocols: []string{proto}, Quota: 900, RateBps: 800, Class: "vip"}
	}
	cfg := &config.Config{Tunnels: []config.Tunnel{
		{ID: "blue", Members: []config.TunnelMember{{PeerID: "first", Role: "exit"}}, Services: []config.TunnelService{svc("web", 8000, "tcp"), svc("voice", 8000, "udp")}},
		{ID: "green", Members: []config.TunnelMember{{PeerID: "second", Role: "exit"}}, Services: []config.TunnelService{svc("web", 8001, "tcp")}},
	}}
	a, e := compileRoutes(cfg)
	if e != nil || len(a.rules) != 3 || !a.entry {
		t.Fatal(e)
	}
	cfg.Tunnels[0], cfg.Tunnels[1] = cfg.Tunnels[1], cfg.Tunnels[0]
	b, e := compileRoutes(cfg)
	if e != nil {
		t.Fatal(e)
	}
	for i := range a.rules {
		r := a.rules[i]
		h := frame.StreamHeader{Class: core.ClassVIP, Proto: r.Protos[0], TargetPort: 9000, Client: netip.MustParseAddrPort("192.0.2.1:2345")}
		p, err := a.openPacket(r, h)
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := b.readOpen(bytes.NewReader(p[1:]), p[0])
		if err != nil || got.TunnelID != r.TunnelID || got.Peers[0] != r.Peers[0] || got.QuotaBytes != 900 || got.RateBps != 800 || got.Class != core.ClassVIP {
			t.Fatal(got, err)
		}
		for _, bad := range [][]byte{{'o'}, {'O', 0}, {'O', 255, 255, 255, 255}} {
			if _, _, err = b.readOpen(bytes.NewReader(bad[1:]), bad[0]); err == nil {
				t.Fatal("invalid selector accepted")
			}
		}
		h.TargetPort++
		if _, err = a.openPacket(r, h); err == nil {
			t.Fatal("target mismatch")
		}
	}
	cfg.Tunnels[0].Services[0].Kind = "mixed"
	if _, e = compileRoutes(cfg); e == nil {
		t.Fatal("silently skipped service")
	}
}

func TestAllEnabledTunnelsRequired(t *testing.T) {
	ts := []node.TunnelStatus{{Enabled: true, ReadyMembers: 1, State: node.TunnelStateReady}, {Enabled: true, ReadyMembers: 1, State: node.TunnelStateDegraded}}
	if tunnelsReady(ts) {
		t.Fatal("partial readiness")
	}
	ts[1].State = node.TunnelStateReady
	if !tunnelsReady(ts) {
		t.Fatal("two tunnels")
	}
	ts[1].QuotaExceeded = true
	if tunnelsReady(ts) {
		t.Fatal("quota")
	}
	ts[1].Enabled = false
	if !tunnelsReady(ts) || tunnelsReady(nil) {
		t.Fatal("disabled handling")
	}
}

func TestExtensionPreservesServiceOwnership(t *testing.T) {
	configFor := func(id string, port uint16) config.Tunnel {
		return config.Tunnel{ID: id, Members: []config.TunnelMember{{PeerID: "first", Role: "exit"}},
			Services: []config.TunnelService{{ID: "web", Kind: "port", Bind: "127.0.0.1", Port: port, TargetPort: 1234, Protocols: []string{"tcp"}}}}
	}
	compile := func(ts ...config.Tunnel) *routeTable {
		table, e := compileRoutes(&config.Config{Tunnels: ts})
		if e != nil {
			t.Fatal(e)
		}
		return table
	}
	green := configFor("green", 9000)
	blue := configFor("blue", 9001)
	old := compile(green)
	extended := compile(blue, green)
	if !extended.contains(old) || old.contains(extended) {
		t.Fatal("extension direction reversed")
	}
	for _, change := range []func(*config.Tunnel){
		func(tun *config.Tunnel) { tun.Services[0].ID = "other" },
		func(tun *config.Tunnel) { tun.Services[0].TargetPort++ },
		func(tun *config.Tunnel) { tun.Services[0].Protocols = []string{"udp"} },
		func(tun *config.Tunnel) { tun.Members[0].PeerID = "other" },
		func(tun *config.Tunnel) { tun.Members[0].Role = "entry" },
		func(tun *config.Tunnel) { tun.Services[0].Quota = 100 },
	} {
		modified := configFor("green", 9000)
		change(&modified)
		if compile(blue, modified).contains(old) {
			t.Fatal("existing socket could be repurposed")
		}
	}
}

func TestTransitionProtectsExistingRoutes(t *testing.T) {
	build := func(target uint16, second bool) *routeTable {
		ts := []config.Tunnel{{ID: "green", Members: []config.TunnelMember{{PeerID: "first", Role: "exit"}}, Services: []config.TunnelService{{ID: "web", Kind: "port", Bind: "127.0.0.1", Port: 9000, TargetPort: target, Protocols: []string{"tcp"}}}}}
		if second {
			ts = append(ts, config.Tunnel{ID: "blue", Members: ts[0].Members, Services: []config.TunnelService{{ID: "app", Kind: "port", Bind: "127.0.0.1", Port: 9001, TargetPort: 8080, Protocols: []string{"tcp"}}}})
		}
		table, err := compileRoutes(&config.Config{Tunnels: ts})
		if err != nil {
			t.Fatal(err)
		}
		return table
	}
	old, next := build(1234, true), build(5678, false)
	changed := build(1234, true)
	changed.roles["green"]["added"] = "exit"
	if !changed.members(old) || changed.contains(old) || next.members(old) {
		t.Fatal("invalid membership boundary")
	}
	changed.roles["green"]["first"] = "entry"
	if changed.members(old) {
		t.Fatal("peer role reversal accepted")
	}
	if next.contains(old) || !next.transition(old) || !old.transition(next) {
		t.Fatal("cutover or rollback rejected")
	}
	next.rules[0].QuotaBytes = 100
	if next.transition(old) {
		t.Fatal("changed limit accepted")
	}
	next = build(5678, false)
	next.keys[0].service = "other"
	if next.transition(old) {
		t.Fatal("renamed service accepted")
	}
}
