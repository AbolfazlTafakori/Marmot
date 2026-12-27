package link

import (
	"strings"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

func TestPanelPairingTopologies(t *testing.T) {
	id, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	for i, typ := range []string{"smartexit", "multihop", "direct"} {
		var src, dst config.Config
		src.Node.ID = "local"
		src.ApplyDefaults()
		dst.Node.ID = "other"
		remote := []string{"192.0.2.2", "2001:db8::1", "192.0.2.3"}[i]
		spec := TunnelSpec{Topology: typ, PublicHost: "127.0.0.1", RemoteHost: remote, Name: "other", Preset: []string{"maxspeed", "cdn", "stealth"}[i], Ports: []PortMapping{{Port: 443, TargetPort: 443}}}
		uri, e := BuildTunnel(&src, id.PublicKey(), id.Sign, spec)
		if e != nil {
			t.Fatal(e)
		}
		env, e := ParseURI(uri)
		if e != nil {
			t.Fatal(e)
		}
		if ApplyEnvelope(&src, env) == nil {
			t.Fatal("paired self")
		}
		if err = ApplyEnvelope(&dst, env); err != nil {
			t.Fatal(err)
		}
		if typ == "smartexit" && dst.Node.Role != "exit" || typ == "multihop" && !dst.Relay.AllowTransit || len(dst.Peers) != 1 || len(dst.Peers[0].Endpoints) == 0 {
			t.Fatal("topology", typ)
		}
		env.InitiatorAddrs = []string{"2001:db8::2", "2001:db8::2", "192.0.2.4"}
		env.Topology = "reverse"
		if err = ApplyEnvelope(&dst, env); err != nil || len(dst.Peers) != 1 || len(dst.Peers[0].IPv6Pool) != 1 || !allOutbound(dst.Peers[0].Endpoints) {
			t.Fatal("reimport", err)
		}
		direct, err := ExportPeerLink(&dst, id.PublicKey(), id.Sign, "local")
		if err != nil {
			t.Fatal(err)
		}
		returned, err := ParseURI(direct)
		if err != nil || returned.TargetID != "local" || returned.Topology != "reverse_ack" {
			t.Fatal("return target", err)
		}
		if _, err = ExportReplyLink(&dst, id.PublicKey(), id.Sign, env); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{"", Prefix, Prefix + "%..", Prefix + "e30.", Prefix + "e30.e30", Prefix + strings.Repeat("x", 70000)} {
		if _, e := ParseURI(raw); e == nil {
			t.Fatal("invalid link accepted")
		}
	}
	for _, spec := range []TunnelSpec{{Name: "self"}, {Name: "pending", Preset: "custom"}, {Name: "pending", Topology: "direct", RemoteHost: "invalid"}} {
		var c config.Config
		c.Node.ID = "self"
		if _, e := BuildTunnel(&c, id.PublicKey(), id.Sign, spec); e == nil {
			t.Fatal("invalid pairing accepted")
		}
	}
}

func TestPanelAmbiguousReplyAndListenerCollision(t *testing.T) {
	var c config.Config
	c.Node.ID = "home"
	c.Peers = []config.Peer{{ID: "one", PublicKey: config.PendingPublicKey}, {ID: "two", PublicKey: config.PendingPublicKey}}
	e := Envelope{TargetID: "home", InitiatorID: "far", IsReply: true}
	if ApplyEnvelope(&c, e) == nil || findExactOrTargetedPending(&c, e) != -1 {
		t.Fatal("ambiguous pending slot")
	}
	e.SlotID = "missing"
	if ApplyEnvelope(&c, e) == nil {
		t.Fatal("missing slot")
	}
	c.Peers = c.Peers[:1]
	e.SlotID = ""
	if findExactOrTargetedPending(&c, e) != 0 {
		t.Fatal("single slot")
	}
	c.Peers = nil
	c.TransportListen = []config.TransportListen{{Transport: "tcp", PortRange: config.PortRange{Lo: 4400, Hi: 4403}}}
	e.IsReply = false
	e.Listeners = []ListenerSpec{{Transport: "tls", Port: 4400}, {Transport: "udp", PortRange: config.PortRange{Lo: 4399, Hi: 4401}}, {Transport: "https", Port: 8000}, {Transport: "ws", Port: 8200}}
	if err := ApplyEnvelope(&c, e); err != nil {
		t.Fatal(err)
	}
	if len(c.TransportListen) != 3 || c.TransportListen[1].Port != 4404 || c.TransportListen[2].Port != 8200 {
		t.Fatal("colliding listener or missing certificate")
	}
}
