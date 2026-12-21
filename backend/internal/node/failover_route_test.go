package node

import (
	"net/netip"
	"testing"
	"time"

	"marmot/internal/core"
	"marmot/internal/mesh"
	"marmot/internal/session"
)

func TestRefusalRequiresExactUnderlay(t *testing.T) {
	meta := session.PathMeta{Transport: "tls", Local: "192.0.2.3:1234", Remote: "198.51.100.1:443"}
	if !refusalCapable(meta) {
		t.Fatal("missing TLS probe")
	}
	failed := routeOf(meta)
	c := mesh.Candidate{Transport: "tls", Remote: failed.Remote, Local: failed.Local}
	if !matchesFailedRoute(c, failed) {
		t.Fatal("same path rejected")
	}
	for _, change := range []func(*mesh.Candidate){
		func(x *mesh.Candidate) { x.Local = netip.MustParseAddr("192.0.2.4") },
		func(x *mesh.Candidate) { x.Remote = netip.MustParseAddrPort("198.51.100.2:443") },
		func(x *mesh.Candidate) { x.Transport = "tcp" },
		func(x *mesh.Candidate) { x.Profile = "local" },
		func(x *mesh.Candidate) { x.Via = "other" },
	} {
		other := c
		change(&other)
		if matchesFailedRoute(other, failed) {
			t.Fatal("wrong refusal source", other)
		}
	}
	for _, name := range []string{"udp", "quic", "kcp", "managed-tcp", "unknown"} {
		if refusalCapable(session.PathMeta{Transport: name}) {
			t.Fatal(name)
		}
	}
	meta.Profile = "local"
	if refusalCapable(meta) {
		t.Fatal("profile is not evidence")
	}
}

func TestRankHealthySessionBeforeStalled(t *testing.T) {
	done := make(chan struct{})
	a := &fakePeerSession{peer: "a", role: session.Initiator, stats: readyDirectStats(time.Millisecond), done: done}
	b := &fakePeerSession{peer: "a", role: session.Responder, stats: readyDirectStats(20 * time.Millisecond), done: done}
	a.stats.AwaitingProgress = true
	ranked, c, ok, _ := rankPeerSessions([]session.PeerSession{a, b}, core.ProtoTCP, 1)
	if !ok || len(ranked) != 2 || ranked[0].sess != b || c.AwaitingProgress {
		t.Fatal("stalled session hid a healthy alternate")
	}
	_, _, ok, _ = rankPeerSessions([]session.PeerSession{a, b}, core.ProtoTCP, 2)
	if ok {
		t.Fatal("lanes from different sessions satisfied one minimum")
	}
}
