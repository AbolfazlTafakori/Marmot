package node

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/session"
)

func TestPhase09PlanRelayRoutesShortestAndFailureDomainDiversity(t *testing.T) {
	edges := []RelayEdge{
		// Primary fast path through R1 (domain dc-a)
		{From: "I1", To: "R1", Cost: 10, FailureDomain: "dc-a", AllowTransit: true},
		{From: "R1", To: "E1", Cost: 10, FailureDomain: "dc-a", AllowTransit: false},
		// Shared-domain slightly slower relay R1b (domain dc-a)
		{From: "I1", To: "R1b", Cost: 15, FailureDomain: "dc-a", AllowTransit: true},
		{From: "R1b", To: "E1", Cost: 15, FailureDomain: "dc-a", AllowTransit: false},
		// Diverse failure-domain backup relay R2 (domain dc-b)
		{From: "I1", To: "R2", Cost: 20, FailureDomain: "dc-b", AllowTransit: true},
		{From: "R2", To: "E1", Cost: 20, FailureDomain: "dc-b", AllowTransit: false},
		// Unauthorized transit node Rno (AllowTransit=false) must never be used as intermediate
		{From: "I1", To: "Rno", Cost: 1, FailureDomain: "dc-x", AllowTransit: false},
		{From: "Rno", To: "E1", Cost: 1, FailureDomain: "dc-x", AllowTransit: false},
		// Negative edge must be ignored
		{From: "I1", To: "E1", Cost: -5, FailureDomain: "bad", AllowTransit: false},
	}

	routes := PlanRelayRoutes("I1", "E1", edges, 3, 2)
	if len(routes) != 2 {
		t.Fatalf("expected 2 routes, got %d: %+v", len(routes), routes)
	}
	// Primary must be I1 -> R1 -> E1 (cost 20; Rno skipped because AllowTransit=false).
	if !slices.Equal(routes[0].Hops, []core.NodeID{"R1", "E1"}) {
		t.Fatalf("primary route = %v, want [R1 E1]", routes[0].Hops)
	}
	// Backup must prefer disjoint failure-domain dc-b ([R2 E1]) over shared dc-a ([R1b E1])!
	if !slices.Equal(routes[1].Hops, []core.NodeID{"R2", "E1"}) {
		t.Fatalf("backup route = %v, want [R2 E1] (diverse failure domain)", routes[1].Hops)
	}
}

// TestPhase09TwoHopRelayAndBoundaryEnforcement exercises a real 4-node chain:
// I1 -> R1 -> R2 -> E1 (2 intermediate relays = 3 hops), plus:
//   - loop/origin-return rejection
//   - unauthorized transit rejection (AllowTransit=false)
//   - exact MaxHops boundary (succeeds at MaxHops=3, rejected at MaxHops=2)
func TestPhase09TwoHopRelayAndBoundaryEnforcement(t *testing.T) {
	idI1, _ := crypto.GenerateIdentity()
	idR1, _ := crypto.GenerateIdentity()
	idR2, _ := crypto.GenerateIdentity()
	idE1, _ := crypto.GenerateIdentity()

	r1Port := freePort(t)
	r2Port := freePort(t)
	e1Port := freePort(t)

	// E1 listens for R2 and trusts I1's key for end-to-end relayed session.
	e1TOML := fmt.Sprintf(`
[node]
id = "e1"
role = "exit"
identity_key_file = "unused"
[relay]
allow_transit = false
max_hops = 3
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "r2"
public_key = %q
[[peers]]
id = "i1"
public_key = %q
`, e1Port, fmtPub(idR2), fmtPub(idI1))

	// R2 relays between R1 and E1 (AllowTransit = true, MaxHops = 3).
	r2TOML := fmt.Sprintf(`
[node]
id = "r2"
role = "relay"
identity_key_file = "unused"
[relay]
allow_transit = true
max_hops = 3
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "r1"
public_key = %q
[[peers]]
id = "e1"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
`, r2Port, fmtPub(idR1), fmtPub(idE1), e1Port)

	// R1 relays between I1 and R2 (AllowTransit = true, MaxHops = 3).
	r1TOML := fmt.Sprintf(`
[node]
id = "r1"
role = "relay"
identity_key_file = "unused"
[relay]
allow_transit = true
max_hops = 3
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "i1"
public_key = %q
[[peers]]
id = "r2"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
`, r1Port, fmtPub(idI1), fmtPub(idR2), r2Port)

	// I1 has direct link ONLY to R1 (no direct link to R2 or E1).
	i1TOML := fmt.Sprintf(`
[node]
id = "i1"
role = "hybrid"
identity_key_file = "unused"
[relay]
allow_transit = false
max_hops = 3
[[peers]]
id = "r1"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
`, fmtPub(idR1), r1Port)

	startFromTOML := func(id *crypto.Identity, toml string) *Node {
		n, err := New(parseNodeCfg(t, toml), id, Options{})
		if err != nil {
			t.Fatalf("new node: %v", err)
		}
		if err := n.Start(); err != nil {
			t.Fatalf("start node: %v", err)
		}
		t.Cleanup(func() { _ = n.Stop() })
		return n
	}

	nE1 := startFromTOML(idE1, e1TOML)
	nR2 := startFromTOML(idR2, r2TOML)
	nR1 := startFromTOML(idR1, r1TOML)
	nI1 := startFromTOML(idI1, i1TOML)

	// Wait for the direct chain links: I1->R1, R1->R2, R2->E1.
	waitPhase06(t, 6*time.Second, func() bool {
		return nI1.directSession("r1") != nil &&
			nR1.directSession("r2") != nil &&
			nR2.directSession("e1") != nil
	})

	// 1) Loop and origin-return routes must be rejected locally before dialing.
	if _, err := nI1.DialRelayRoute(context.Background(), []core.NodeID{"r1", "i1"}); err == nil {
		t.Fatal("origin-return route [r1 i1] must be rejected")
	}
	if _, err := nI1.DialRelayRoute(context.Background(), []core.NodeID{"r1", "r1", "e1"}); err == nil {
		t.Fatal("loop route [r1 r1 e1] must be rejected")
	}
	// Exceeding MaxHops (4 hops > MaxHops=3) must be rejected.
	if _, err := nI1.DialRelayRoute(context.Background(), []core.NodeID{"r1", "r2", "x", "e1"}); err == nil {
		t.Fatal("route exceeding MaxHops must be rejected")
	}

	// 2) Transit check directly enforces AllowTransit=false on E1 and MaxHops boundary on R1.
	if code, _ := nE1.transitCheck("r2", []core.NodeID{"i1"}); code != frame.ReplyDenied {
		t.Fatalf("E1 with allow_transit=false returned code=%d, want ReplyDenied", code)
	}
	if code, _ := nR1.transitCheck("i1", []core.NodeID{"r2", "x", "e1"}); code != frame.ReplyDenied {
		t.Fatalf("R1 with len(route)==MaxHops returned code=%d, want ReplyDenied", code)
	}

	// 3) Real 2-intermediate-relay (3-hop) path: I1 -> R1 -> R2 -> E1!
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	relConn, err := nI1.DialRelayRoute(ctx, []core.NodeID{"r1", "r2", "e1"})
	if err != nil {
		t.Fatalf("2-hop DialRelayRoute [r1 r2 e1] failed: %v", err)
	}

	// Establish a real end-to-end encrypted v2 session from I1 to E1 over the 2-relay path!
	e2eSess, err := session.Dial(ctx, session.DialConfig{
		Local:   idI1,
		LocalID: "i1",
		Peer:    "e1",
		PeerKey: idE1.PublicKey(),
		Caps:    crypto.CapMultipath | crypto.CapUDP,
		Conn: session.ConnConfig{
			Role:          session.Initiator,
			SendBuffer:    1 << 20,
			ProbeInterval: 200 * time.Millisecond,
			DeadAfter:     3 * time.Second,
			ResumeTimeout: 5 * time.Second,
		},
	}, relConn, session.PathMeta{Transport: "relay", Local: "i1", Remote: "via r1"})
	if err != nil {
		t.Fatalf("end-to-end session over 2-hop relay failed: %v", err)
	}
	defer func() { _ = e2eSess.Close() }()

	if !e2eSess.Stats().Ready {
		t.Fatal("end-to-end 2-hop relayed session is not Ready")
	}
	// Both R1 and R2 must observe active transit == 1!
	waitPhase06(t, 3*time.Second, func() bool {
		return nR1.Snapshot().Transit.Active >= 1 && nR2.Snapshot().Transit.Active >= 1
	})
}

func fmtPub(id *crypto.Identity) string {
	return config.FormatPublicKey(id.PublicKey())
}
