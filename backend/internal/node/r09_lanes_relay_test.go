package node

import (
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
)

// TestR09MultiHopRelayEndToEndFromConfig proves R09.4 from the real public
// configuration path (TOML -> Node.Start -> peer_link -> relayVias ->
// DialRelayRoute -> R1.servePath -> R2.servePath -> E.acceptorHandle -> TCP
// service -> independent backend):
//   - Direct I->E and 1-hop I->R1->E / I->R2->E links do NOT exist at all.
//   - Both R1 and R2 observe non-zero transitBytes.
//   - Stopping R1 automatically fails over to backup 2-relay chain I->R3->R2->E.
//   - Config validation rejects loop routes and routes exceeding max_hops.
func TestR09MultiHopRelayEndToEndFromConfig(t *testing.T) {
	// Negative controls on config validation first.
	if _, err := config.Parse([]byte(`
[node]
id = "entry-i"
identity_key_file = "unused"
[relay]
max_hops = 2
  [[relay.routes]]
  target = "exit-e"
  hops = ["r1", "r2"]
`)); err == nil || !strings.Contains(err.Error(), "max_hops") {
		t.Fatalf("expected max_hops validation error, got: %v", err)
	}
	if _, err := config.Parse([]byte(`
[node]
id = "entry-i"
identity_key_file = "unused"
[relay]
max_hops = 4
  [[relay.routes]]
  target = "exit-e"
  hops = ["r1", "entry-i"]
`)); err == nil || !strings.Contains(err.Error(), "loop") {
		t.Fatalf("expected loop validation error, got: %v", err)
	}

	// Independent backend behind exit-e.
	var backendAccepts atomic.Int64
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			backendAccepts.Add(1)
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 128)
				n, _ := conn.Read(buf)
				_, _ = conn.Write(append([]byte("E:"), buf[:n]...))
			}(c)
		}
	}()
	backendPort := uint16(ln.Addr().(*net.TCPAddr).Port)

	idI, _ := crypto.GenerateIdentity()
	idR1, _ := crypto.GenerateIdentity()
	idR3, _ := crypto.GenerateIdentity()
	idR2, _ := crypto.GenerateIdentity()
	idE, _ := crypto.GenerateIdentity()

	pR1 := freePort(t)
	pR3 := freePort(t)
	pR2 := freePort(t)
	pE := freePort(t)
	userPort := freePort(t)

	// E: knows only R2 (for direct hop) and entry-i (for end-to-end Noise IK!).
	eTOML := fmt.Sprintf(`
[node]
id = "exit-e"
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
[session]
version = 2
[relay]
allow_transit = false
max_hops = 3
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "relay-r2"
public_key = %q
[[peers]]
id = "entry-i"
public_key = %q
`, pE, config.FormatPublicKey(idR2.PublicKey()), config.FormatPublicKey(idI.PublicKey()))

	// R2: allows transit, listens for R1/R3, dials E.
	r2TOML := fmt.Sprintf(`
[node]
id = "relay-r2"
role = "relay"
identity_key_file = "unused"
[session]
version = 2
[relay]
allow_transit = true
max_hops = 3
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "relay-r1"
public_key = %q
[[peers]]
id = "relay-r3"
public_key = %q
[[peers]]
id = "exit-e"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
`, pR2, config.FormatPublicKey(idR1.PublicKey()), config.FormatPublicKey(idR3.PublicKey()),
		config.FormatPublicKey(idE.PublicKey()), pE)

	// R1 and R3: allow transit, listen for I, dial R2 (NO link to E!).
	makeEdgeRelay := func(id string, listenPort uint16) string {
		return fmt.Sprintf(`
[node]
id = %q
role = "relay"
identity_key_file = "unused"
[session]
version = 2
[relay]
allow_transit = true
max_hops = 3
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "entry-i"
public_key = %q
[[peers]]
id = "relay-r2"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
`, id, listenPort, config.FormatPublicKey(idI.PublicKey()), config.FormatPublicKey(idR2.PublicKey()), pR2)
	}

	// I: dials R1 and R3 directly; reaches E ONLY via [[relay.routes]] (NO direct endpoints for E!).
	iTOML := fmt.Sprintf(`
[node]
id = "entry-i"
role = "hybrid"
identity_key_file = "unused"
[session]
version = 2
probe_interval = "200ms"
[relay]
allow_transit = false
max_hops = 3
  [[relay.routes]]
  target = "exit-e"
  hops = ["relay-r1", "relay-r2"]
  [[relay.routes]]
  target = "exit-e"
  hops = ["relay-r3", "relay-r2"]
[steering]
tunneled_ports = [%d]
  [steering.port_map]
  "%d" = %d
[[peers]]
id = "relay-r1"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[peers]]
id = "relay-r3"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[peers]]
id = "exit-e"
public_key = %q
`, userPort, userPort, backendPort,
		config.FormatPublicKey(idR1.PublicKey()), pR1,
		config.FormatPublicKey(idR3.PublicKey()), pR3,
		config.FormatPublicKey(idE.PublicKey()))

	nE := startTestNode(t, eTOML, idE)
	nR2 := startTestNode(t, r2TOML, idR2)
	nR1 := startTestNode(t, makeEdgeRelay("relay-r1", pR1), idR1)
	nR3 := startTestNode(t, makeEdgeRelay("relay-r3", pR3), idR3)
	nI := startTestNode(t, iTOML, idI)
	_ = nE

	waitPeersReady(t, nR2, []core.NodeID{"exit-e"}, 10*time.Second)
	waitPeersReady(t, nR1, []core.NodeID{"relay-r2"}, 10*time.Second)
	waitPeersReady(t, nR3, []core.NodeID{"relay-r2"}, 10*time.Second)
	waitPeersReady(t, nI, []core.NodeID{"relay-r1", "relay-r3"}, 10*time.Second)
	waitPhase06(t, 10*time.Second, func() bool {
		for _, p := range nI.Snapshot().Peers {
			if p.ID == "exit-e" && p.State == "relayed" && len(p.Sessions) > 0 && p.Sessions[0].Ready {
				return true
			}
		}
		return false
	})

	// 1) Send end-to-end TCP service traffic over I -> R1/R3 -> R2 -> E.
	got, err := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", userPort), "multihop-1")
	if err != nil || got != "E:multihop-1" {
		t.Fatalf("multihop echo 1 failed: got=%q err=%v", got, err)
	}
	if backendAccepts.Load() == 0 {
		t.Fatal("backend behind exit-e did not observe any accept")
	}

	// Verify R2 and at least one of R1/R3 are actively carrying transit paths.
	waitPhase06(t, 5*time.Second, func() bool {
		return nR2.transit.Load() > 0 && (nR1.transit.Load() > 0 || nR3.transit.Load() > 0)
	})

	// Stop an edge carrying transit, even if R3 won the initial dial.
	// Wait for live transit through the survivor before checking the echo.
	victim, survivor := nR1, nR3
	if nR1.transit.Load() == 0 {
		victim, survivor = nR3, nR1
	}
	if err := victim.Stop(); err != nil {
		t.Fatal(err)
	}
	waitPhase06(t, 12*time.Second, func() bool {
		if survivor.transit.Load() == 0 || nR2.transit.Load() == 0 {
			return false
		}
		res, derr := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", userPort), "multihop-failover")
		return derr == nil && res == "E:multihop-failover" && survivor.transit.Load() > 0
	})
}

// TestR09TwoTunnelsEachTwoActiveLanesSharedPeer proves R09.1:
// Two independent tunnels (tun-a, tun-c) sharing the same peer pair each
// establish 2 active lanes (target_active_lanes = 2, max_total_lanes = 2)
// and carry verified end-to-end traffic without cross-talk.
func TestR09TwoTunnelsEachTwoActiveLanesSharedPeer(t *testing.T) {
	backendA := startTaggedTCPEcho(t, "A:")
	backendC := startTaggedTCPEcho(t, "C:")

	entryID, _ := crypto.GenerateIdentity()
	exitID, _ := crypto.GenerateIdentity()
	inter1 := freePort(t)
	inter2 := freePort(t)
	userA := freePort(t)
	userC := freePort(t)

	exitTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "exit-lanes"
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
[session]
version = 2
[[transport_listen]]
transport = "tcp"
port = %d
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "entry-lanes"
public_key = %q
[[tunnels]]
id = "tun-a"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-lanes"
  lanes = {active=2, warm=0, ready=2, adaptive=false}
  role = "entry"
  [[tunnels.services]]
  id = "svc-a"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-c"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-lanes"
  lanes = {active=2, warm=0, ready=2, adaptive=false}
  role = "entry"
  [[tunnels.services]]
  id = "svc-c"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, inter1, inter2, config.FormatPublicKey(entryID.PublicKey()),
		freePort(t), backendA, freePort(t), backendC)

	entryTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "entry-lanes"
role = "hybrid"
identity_key_file = "unused"
[session]
version = 2
probe_interval = "200ms"
standby_paths = 3
[[peers]]
id = "exit-lanes"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d, %d]
[[tunnels]]
id = "tun-a"
mode = "relay"
  [tunnels.policy]
  target_active_lanes = 2
  max_total_lanes = 2
  [[tunnels.members]]
  peer_id = "exit-lanes"
  role = "exit"
  [[tunnels.services]]
  id = "svc-a"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-c"
mode = "relay"
  [tunnels.policy]
  target_active_lanes = 2
  max_total_lanes = 2
  [[tunnels.members]]
  peer_id = "exit-lanes"
  role = "exit"
  [[tunnels.services]]
  id = "svc-c"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(exitID.PublicKey()), inter1, inter2,
		userA, backendA, userC, backendC)

	exit := startTestNode(t, exitTOML, exitID)
	entry := startTestNode(t, entryTOML, entryID)
	waitTunnelsReady(t, entry, []string{"tun-a", "tun-c"}, 10*time.Second)
	waitTunnelsReady(t, exit, []string{"tun-a", "tun-c"}, 10*time.Second)

	// Wait until both tunnels reach 2 established lanes independently.
	waitPhase06(t, 10*time.Second, func() bool {
		aOK, cOK := false, false
		for _, ts := range entry.Tunnels() {
			if ts.ID == "tun-a" && ts.ActiveLanes >= 2 {
				aOK = true
			}
			if ts.ID == "tun-c" && ts.ActiveLanes >= 2 {
				cOK = true
			}
		}
		return aOK && cOK
	})

	gotA, err := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", userA), "ping-a")
	if err != nil || gotA != "A:ping-a" {
		t.Fatalf("tun-a echo failed: got=%q err=%v", gotA, err)
	}
	gotC, err := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", userC), "ping-c")
	if err != nil || gotC != "C:ping-c" {
		t.Fatalf("tun-c echo failed: got=%q err=%v", gotC, err)
	}

	// Count ACKed payload, not just established sockets. The tagged echo
	// inserts a prefix at every backend read, regardless of TCP boundaries.
	for _, tc := range []struct {
		id, tag string
		port    uint16
	}{
		{"tun-a", "A:", userA}, {"tun-c", "C:", userC},
	} {
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", tc.port), 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		payload := strings.Repeat("0123456789abcdef", 1<<17)
		done := make(chan error, 1)
		go func() {
			_, err := io.WriteString(c, payload)
			if err == nil {
				err = c.(*net.TCPConn).CloseWrite()
			}
			done <- err
		}()
		raw, err := io.ReadAll(io.LimitReader(c, int64(3*len(payload)+1)))
		if err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(raw), tc.tag) || strings.ReplaceAll(string(raw), tc.tag, "") != payload {
			t.Fatalf("%s tagged payload mismatch", tc.id)
		}
		ss := entry.tunnels[core.NodeID(tc.id)].links["exit-lanes"].session()
		if ss == nil {
			t.Fatalf("%s lost session", tc.id)
		}
		waitPhase06(t, 3*time.Second, func() bool {
			paths := ss.Stats().Paths
			return len(paths) == 2 && paths[0].UsefulBytesAcked >= 16384 && paths[1].UsefulBytesAcked >= 16384
		})
		for _, p := range ss.Stats().Paths {
			t.Logf("%s path=%d useful_ack=%d", tc.id, p.ID, p.UsefulBytesAcked)
		}
		waitPhase06(t, 3*time.Second, func() bool {
			for _, in := range exit.acceptor.Sessions() {
				if string(in.TunnelID()) != tc.id {
					continue
				}
				paths := in.Stats().Paths
				if len(paths) == 2 && paths[0].Active && paths[1].Active && paths[0].UsefulBytesAcked >= 16384 && paths[1].UsefulBytesAcked >= 16384 {
					return true
				}
			}
			return false
		})
	}
	before := exit.Tunnels()[0].Members[0].Paths[0].Session
	reduced := strings.Replace(exitTOML, "active=2, warm=0, ready=2", "active=1, warm=1, ready=1", 1)
	if err := exit.Reload(parseNodeCfg(t, reduced)); err != nil {
		t.Fatal(err)
	}
	waitPhase06(t, 3*time.Second, func() bool {
		ts := exit.Tunnels()
		return len(ts) == 2 && ts[0].ActiveLanes == 1 && ts[0].StandbyLanes == 1 && ts[1].ActiveLanes == 2 && ts[0].Members[0].Paths[0].Session == before
	})
}
