package node

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/scheduler"
	"marmot/internal/session"
	"marmot/internal/steering"
)

// TestR08Weighted1To3TenThousandConnections proves R08.3 from the real product
// path (Node.Open -> routeSessionsScoped -> Noise v2 session -> Exit Forwarder
// -> independent TCP backend accept counters): with 1:3 peer weights over
// 10,000 short connections, exit-w1 receives 25% ± 3pp and exit-w3 receives
// 75% ± 3pp with zero errors and zero unauthorized peers.
func TestR08Weighted1To3TenThousandConnections(t *testing.T) {
	hold := os.Getenv("MARMOT_R08_HOLD") == "1"
	var live, accepts1, accepts3 atomic.Int64
	startFastBackend := func(counter *atomic.Int64, addr string) uint16 {
		ln, err := net.Listen("tcp4", addr)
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
				counter.Add(1)
				live.Add(1)
				go func(conn net.Conn) {
					defer live.Add(-1)
					defer conn.Close()
					_, _ = io.Copy(conn, conn)
				}(c)
			}
		}()
		return uint16(ln.Addr().(*net.TCPAddr).Port)
	}

	b1 := startFastBackend(&accepts1, "127.0.0.1:0")
	startFastBackend(&accepts3, fmt.Sprintf("127.0.0.2:%d", b1))

	entryID, _ := crypto.GenerateIdentity()
	exit1ID, _ := crypto.GenerateIdentity()
	exit3ID, _ := crypto.GenerateIdentity()
	inter1 := freePort(t)
	inter3 := freePort(t)
	makeExit := func(id, host string, listenPort uint16) string {
		return fmt.Sprintf(`
schema_version = 2
[node]
id = %q
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
target_host = %q
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "entry-r08"
public_key = %q
[[tunnels]]
id = "tun-w13"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-r08"
  role = "entry"
  [[tunnels.services]]
  id = "svc-w"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, id, host, listenPort, config.FormatPublicKey(entryID.PublicKey()), freePort(t), b1)
	}

	entryTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "entry-r08"
role = "hybrid"
identity_key_file = "unused"
[session]
version = 2
probe_interval = "200ms"
[[peers]]
id = "exit-w1"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[peers]]
id = "exit-w3"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[tunnels]]
id = "tun-w13"
mode = "relay"
  [tunnels.policy]
  routing = "balanced"
  [[tunnels.members]]
  peer_id = "exit-w1"
  role = "exit"
  weight = 1
  [[tunnels.members]]
  peer_id = "exit-w3"
  role = "exit"
  weight = 3
  [[tunnels.services]]
  id = "svc-w"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(exit1ID.PublicKey()), inter1,
		config.FormatPublicKey(exit3ID.PublicKey()), inter3,
		freePort(t), b1)

	startTestNode(t, makeExit("exit-w1", "127.0.0.1", inter1), exit1ID)
	startTestNode(t, makeExit("exit-w3", "127.0.0.2", inter3), exit3ID)
	entry := startTestNode(t, entryTOML, entryID)

	waitPhase06(t, 10*time.Second, func() bool {
		for _, ts := range entry.Tunnels() {
			if ts.ID == "tun-w13" && ts.ReadyMembers == 2 {
				return true
			}
		}
		return false
	})

	allowed := []core.NodeID{"exit-w1", "exit-w3"}
	const realConns = 10000
	var wg sync.WaitGroup
	var openErrs atomic.Int64
	sem := make(chan struct{}, 16)
	streams := make([]session.Stream, realConns)
	defer func() {
		for _, st := range streams {
			if st != nil {
				_ = st.Close()
			}
		}
	}()
	for index := range realConns {
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			st, err := entry.Open(ctx, steering.Rule{
				TunnelID:   "tun-w13",
				Peers:      allowed,
				TargetPort: b1,
			}, frame.StreamHeader{
				Proto:      core.ProtoTCP,
				Class:      core.ClassTunneled,
				TargetPort: b1,
				Client:     netip.MustParseAddrPort("127.0.0.1:4444"),
			})
			cancel()
			if err != nil {
				if openErrs.Add(1) <= 3 {
					t.Logf("open failure: %v", err)
				}
				return
			}
			_ = st.SetReadDeadline(time.Now().Add(5 * time.Second))
			var got [1]byte
			_, we := st.Write([]byte{77})
			_, re := io.ReadFull(st, got[:])
			if we != nil || re != nil || got[0] != 77 {
				openErrs.Add(1)
			}
			if hold {
				streams[index] = st
			} else {
				_ = st.Close()
			}
		}()
	}
	wg.Wait()
	if openErrs.Load() != 0 {
		t.Fatalf("expected 0 real open errors, got %d", openErrs.Load())
	}
	if hold {
		verify := func() {
			t.Helper()
			if got := live.Load(); got != realConns {
				t.Fatalf("expected %d live sockets, got %d", realConns, got)
			}
		}
		verify()
		gate := make(chan struct{})
		for index, st := range streams {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				_ = st.SetReadDeadline(time.Now().Add(15 * time.Second))
				_ = st.SetWriteDeadline(time.Now().Add(15 * time.Second))
				msg := [2]byte{byte(index >> 8), byte(index)}
				var got [2]byte
				_, we := st.Write(msg[:])
				_, re := io.ReadFull(st, got[:])
				if we != nil || re != nil || got != msg {
					openErrs.Add(1)
				}
			}()
		}
		close(gate)
		wg.Wait()
		verify()
		t.Logf("simultaneously live=%d second-wave errors=%d", live.Load(), openErrs.Load())
		if openErrs.Load() != 0 {
			t.Fatal("concurrent echo failed")
		}
	}
	a, b := accepts1.Load(), accepts3.Load()
	t.Logf("real backend accepts: weight1=%d weight3=%d", a, b)
	if a+b != realConns || a < 2200 || a > 2800 {
		t.Fatalf("invalid distribution %d:%d", a, b)
	}
}

// TestR08HysteresisWiredInRealRouter proves R08.1: HysteresisSelector is wired
// into Node.hysteresisSelect (called by routeSessionsScoped for low_latency)
// and suppresses flapping when two exits are within 15% cost while switching
// cleanly after 3 consecutive >15% improvements.
func TestR08HysteresisWiredInRealRouter(t *testing.T) {
	id, _ := crypto.GenerateIdentity()
	n, err := New(parse(t, `
[node]
id = "hyst-node"
identity_key_file = "unused"
`), id, Options{})
	if err != nil {
		t.Fatal(err)
	}

	// Initial pick: exit-a (20ms) beats exit-b (30ms).
	got := n.hysteresisSelect(routeScope{tunnel: "tun-ll"}, []scheduler.Candidate{
		{Peer: "exit-a", Weight: 1, RTT: 20 * time.Millisecond},
		{Peer: "exit-b", Weight: 1, RTT: 30 * time.Millisecond},
	})
	if got != "exit-a" {
		t.Fatalf("initial pick = %s, want exit-a", got)
	}

	// Small 5% improvement by exit-b (19ms vs 20ms) MUST NOT flap away from exit-a.
	for range 5 {
		got = n.hysteresisSelect(routeScope{tunnel: "tun-ll"}, []scheduler.Candidate{
			{Peer: "exit-a", Weight: 1, RTT: 20 * time.Millisecond},
			{Peer: "exit-b", Weight: 1, RTT: 19 * time.Millisecond},
		})
		if got != "exit-a" {
			t.Fatalf("flapped on <15%% improvement: got %s", got)
		}
	}

	// Sustained >15% improvement by exit-b (10ms vs 20ms) switches on sample 3.
	for i := range 3 {
		got = n.hysteresisSelect(routeScope{tunnel: "tun-ll"}, []scheduler.Candidate{
			{Peer: "exit-a", Weight: 1, RTT: 20 * time.Millisecond},
			{Peer: "exit-b", Weight: 1, RTT: 10 * time.Millisecond},
		})
		if i < 2 && got != "exit-a" {
			t.Fatalf("switched too early on sample %d: got %s", i+1, got)
		}
	}
	if got != "exit-b" {
		t.Fatalf("did not switch after 3 consecutive >15%% improvements: got %s", got)
	}
}

func TestPrimarySelectionIsolatedByServiceAndClass(t *testing.T) {
	n := &Node{}
	a := routeScope{tunnel: "t", service: "web", class: core.ClassTunneled}
	b := a
	b.service = "dns"
	c := a
	c.class = core.ClassVIP
	peers := []scheduler.Candidate{{Peer: "x", Weight: 1, RTT: 20 * time.Millisecond}, {Peer: "y", Weight: 1, RTT: 22 * time.Millisecond}}
	if n.hysteresisSelect(a, peers) != "x" {
		t.Fatal("unexpected initial selection")
	}
	peers[1].RTT = 19 * time.Millisecond
	for _, scope := range []routeScope{b, c} {
		if n.hysteresisSelect(scope, peers) != "y" {
			t.Fatal("shared primary across routing scopes")
		}
	}
	if n.hysteresisSelect(a, peers) != "x" {
		t.Fatal("other service changed previous preference")
	}
}

func TestHotUpdateDoesNotMutateRoutingSnapshot(t *testing.T) {
	tr := &tunnelRuntime{memberWeights: map[core.NodeID]int{"p": 2}, memberPriorities: map[core.NodeID]int{"p": 4}}
	w, pr := tr.memberWeights, tr.memberPriorities
	tr.applyHotUpdate(config.Tunnel{Members: []config.TunnelMember{{PeerID: "p", Weight: 10, Priority: 0}}})
	if w["p"] != 2 || pr["p"] != 4 || tr.memberWeights["p"] != 10 || tr.memberPriorities["p"] != 0 {
		t.Fatal("previous routing snapshot was modified")
	}
}
