package node

import (
	"net/netip"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/mesh"
	"marmot/internal/session"
)

func TestManagedFixedRoute(t *testing.T) {
	p := config.Peer{IPv4Pool: []string{"192.0.2.1", "192.0.2.2"}, Endpoints: []config.Endpoint{
		{Transport: "managed-tcp", Direction: "outbound", Ports: []uint16{8001}, Family: "ipv4", Options: map[string]any{"profile": "marmot-awg@west", "target": "10.1.1.2"}},
		{Transport: "tcp", Direction: "outbound", Ports: []uint16{8002}, Family: "ipv4"},
	}}
	cs, unknown := mesh.Expand(peerSpec(&p), mesh.Locals{V4: parseAddrs([]string{"10.0.0.1", "10.0.0.2"})}, transportKnown)
	if len(unknown) != 0 || len(cs) != 5 || cs[0].Local.IsValid() || cs[0].Remote != netip.MustParseAddrPort("10.1.1.2:8001") {
		t.Fatalf("%+v %v", cs, unknown)
	}
	a := cs[0]
	b := a
	b.Profile = "marmot-awg@east"
	if a.Profile != "marmot-awg@west" || a.Key() == b.Key() || mesh.SameRoute(a.Route(), b.Route()) {
		t.Fatal("overlapping destinations lost profile identity")
	}
}

func TestManagedLaneHealth(t *testing.T) {
	policy := config.TunnelPolicy{MinReadyLanes: 2, TargetActiveLanes: 2}
	st := session.ConnStats{Ready: true, Paths: []session.PathInfo{{Active: true, Suspect: true}, {Active: true, Draining: true}, {Active: true, ID: 3}, {}}}
	if p, ok := activePath(st); !ok || p.ID != 3 {
		t.Fatal("unhealthy path selected")
	}
	h := laneHealth(st, policy)
	if !h.ready || h.onTarget || h.active != 1 || h.standby != 1 {
		t.Fatal(h)
	}
	policy.AdaptiveLanes = true
	if !laneHealth(st, policy).onTarget {
		t.Fatal("healthy standby ignored")
	}
	st.Paths = st.Paths[:3]
	if laneHealth(st, policy).onTarget {
		t.Fatal("unhealthy paths counted")
	}
	st.Ready = false
	if laneHealth(st, policy) != (sessionHealth{}) {
		t.Fatal("unready session counted")
	}
}

func TestStandbyDemandAndAdmission(t *testing.T) {
	paths := []session.PathInfo{{Active: true}, {Suspect: true}}
	st := session.ConnStats{Ready: true, Paths: paths}
	if meetsMinimum(st, 2) || !meetsMinimum(st, 1) {
		t.Fatal("minimum counts suspect")
	}
	paths[1].SuspectSince = time.Now()
	if a, _ := standbyDemand(paths, 2, true); a {
		t.Fatal("transient probe delay rotated a path")
	}
	paths[1].SuspectSince = time.Now().Add(-time.Second)
	paths[1].RTT = time.Second
	if a, _ := standbyDemand(paths, 2, true); a {
		t.Fatal("high RTT path rotated prematurely")
	}
	paths[1].RTT = time.Millisecond
	if a, b := standbyDemand(paths, 2, true); !a || !b {
		t.Fatal("suspect not rotated")
	}
	if a, _ := standbyDemand(append(paths, session.PathInfo{}), 2, true); a {
		t.Fatal("unbounded replacement")
	}
	if a, _ := standbyDemand(paths, 2, false); a {
		t.Fatal("legacy overfill")
	}
	paths[1] = session.PathInfo{Draining: true}
	if a, b := standbyDemand(paths, 2, true); !a || b {
		t.Fatal("draining slot retired twice")
	}
	policy := config.TunnelPolicy{MinReadyLanes: 1, TargetActiveLanes: 1, WarmStandbyLanes: 1}
	if laneHealth(st, policy).onTarget {
		t.Fatal("missing reserve")
	}
	paths[1] = session.PathInfo{}
	if !laneHealth(st, policy).onTarget || !meetsMinimum(st, 2) {
		t.Fatal("healthy reserve ignored")
	}
	if a, _ := standbyDemand(paths, 2, true); a {
		t.Fatal("overfill")
	}
}

func TestMemberUsageSurvivesDisable(t *testing.T) {
	cfg := config.Tunnel{ID: "test", Members: []config.TunnelMember{{PeerID: "edge", Quota: 100}}}
	tr := newTunnelRuntime(cfg, nil)
	q := tr.memberQuotas["edge"]
	if !q.Charge(80) {
		t.Fatal("charge failed")
	}
	off := false
	cfg.Members[0].Enabled = &off
	disabled := newTunnelRuntime(cfg, tr)
	if disabled.allowedMembers["edge"] || disabled.memberQuotas["edge"] != q {
		t.Fatal("disabled member lost usage or retained access")
	}
	q.Charge(10)
	cfg.Members[0].Enabled = nil
	restored := newTunnelRuntime(cfg, disabled).memberQuotas["edge"]
	if restored.Used() != 90 || restored.Charge(11) {
		t.Fatal("quota reset")
	}
}
