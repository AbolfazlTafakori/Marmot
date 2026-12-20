package node

import (
	"testing"

	"marmot/internal/config"
	"marmot/internal/core"
)

func TestMemberLaneHotUpdateIsIndependent(t *testing.T) {
	a, b := &peerLink{}, &peerLink{}
	tr := tunnelRuntime{links: map[core.NodeID]*peerLink{"a": a, "b": b}}
	cfg := config.Tunnel{Policy: config.TunnelPolicy{TargetActiveLanes: 2, WarmStandbyLanes: 1}, Members: []config.TunnelMember{
		{PeerID: "a", Lanes: &config.LaneOverride{Active: 4, Warm: 2, Ready: 1, Adaptive: true}}, {PeerID: "b"},
	}}
	tr.applyHotUpdate(cfg)
	if x, y := a.laneLimits(); x != 4 || y != 6 {
		t.Fatal(x, y)
	}
	cfg.Policy.TargetActiveLanes = 3
	tr.applyHotUpdate(cfg)
	if x, y := a.laneLimits(); x != 4 || y != 6 {
		t.Fatal(x, y)
	}
	if x, y := b.laneLimits(); x != 3 || y != 4 {
		t.Fatal(x, y)
	}
	cfg.Members = []config.TunnelMember{{PeerID: "a"}, {PeerID: "b"}}
	tr.applyHotUpdate(cfg)
	if x, y := a.laneLimits(); x != 3 || y != 4 {
		t.Fatal(x, y)
	}
}
