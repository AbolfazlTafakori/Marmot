package node

import (
	"log/slog"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

func TestFleetMasqueFramedUDP(t *testing.T) {
	for _, tc := range []struct {
		fleet     bool
		endpoints []string
		datagrams bool
	}{
		{true, []string{"masque", "masque"}, false},
		{false, []string{"masque"}, true},
		{true, []string{"masque", "udp"}, true},
		{true, []string{"udp"}, true},
		{true, nil, true},
	} {
		n := &Node{log: slog.Default(), externalSteering: tc.fleet}
		c := &config.Config{}
		c.Session.Version = 2
		for _, name := range tc.endpoints {
			c.Peers = append(c.Peers, config.Peer{Endpoints: []config.Endpoint{{Transport: name}}})
		}
		caps := n.localCaps(c)
		if (caps&crypto.CapDatagrams != 0) != tc.datagrams || caps&crypto.CapMultipath == 0 || caps&crypto.CapUDP == 0 {
			t.Fatal(tc, caps)
		}
		if n.linkDeps(c).caps != caps {
			t.Fatal("reload capability mismatch")
		}
	}
}
