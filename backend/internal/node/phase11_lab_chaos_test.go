package node

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/session"
	"marmot/internal/testports"
)

type chaosReport struct {
	Scenario    string  `json:"scenario"`
	Seed        uint64  `json:"seed"`
	SampleCount int     `json:"sample_count"`
	Successes   int     `json:"successes"`
	Failures    int     `json:"failures"`
	Resets      int     `json:"resets"`
	P50Ms       float64 `json:"p50_ms"`
	P95Ms       float64 `json:"p95_ms"`
	P99Ms       float64 `json:"p99_ms"`
	MaxMs       float64 `json:"max_ms"`
	Passed      bool    `json:"passed"`
}

func percentileMs(samples []time.Duration, pct float64) float64 {
	if len(samples) == 0 {
		return 0
	}
	cp := slices.Clone(samples)
	slices.Sort(cp)
	idx := int(float64(len(cp)-1) * pct)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return float64(cp[idx].Microseconds()) / 1000.0
}

// Keep each node's planned ports bound while other fixtures start.
func labPorts(t *testing.T) (reserve func() uint16, release func()) {
	t.Helper()
	return testports.Group(t)
}

// TestPhase11Reference3x3TopologyAndABCDTunnels builds the full Section 1
// reference topology (I1/I2/I3 × E1/E2/E3 with overlapping non-full-mesh
// groups and tunnels A, B, C, D on I1), proves live traffic on A and B while
// C is stopped, edited, and restarted with zero disruption to A and B.
func TestPhase11Reference3x3TopologyAndABCDTunnels(t *testing.T) {
	idI := make([]*crypto.Identity, 3)
	idE := make([]*crypto.Identity, 3)
	for i := range 3 {
		idI[i], _ = crypto.GenerateIdentity()
		idE[i], _ = crypto.GenerateIdentity()
	}

	var ePort [3]uint16
	reserve, release := labPorts(t)
	svcA := startTaggedTCPEcho(t, "A:")
	svcB := startTaggedTCPEcho(t, "B:")
	svcC := startTaggedTCPEcho(t, "C:")
	svcD := startTaggedTCPEcho(t, "D:")

	// E1 serves A, B, C from I1 and I2; E2 serves A, D from I1, I2, I3; E3 serves B, D from I1, I3.
	startExit := func(idx int, allowedIngress []int, tunnelsTOML string) *Node {
		ePort[idx] = reserve()
		var peers string
		for _, ii := range allowedIngress {
			peers += fmt.Sprintf("[[peers]]\nid = \"i%d\"\npublic_key = %q\n", ii+1, config.FormatPublicKey(idI[ii].PublicKey()))
		}
		toml := fmt.Sprintf(`
schema_version = 2
[node]
id = "e%d"
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
[[transport_listen]]
transport = "tcp"
port = %d
%s
%s
`, idx+1, ePort[idx], peers, tunnelsTOML)
		n, err := New(parseNodeCfg(t, toml), idE[idx], Options{})
		if err != nil {
			t.Fatalf("new e%d: %v", idx+1, err)
		}
		release()
		if err := n.Start(); err != nil {
			t.Fatalf("start e%d: %v", idx+1, err)
		}
		t.Cleanup(func() { _ = n.Stop() })
		return n
	}

	makeExitTun := func(tid string, ing []int, target uint16) string {
		s := fmt.Sprintf("[[tunnels]]\nid = %q\nname = %q\nmode = \"relay\"\n", tid, tid)
		for _, ii := range ing {
			s += fmt.Sprintf("[[tunnels.members]]\npeer_id = \"i%d\"\nrole = \"entry\"\nweight = 10\n", ii+1)
		}
		s += fmt.Sprintf("[[tunnels.services]]\nid = \"svc\"\nkind = \"port\"\nport = %d\ntarget_port = %d\nprotocols = [\"tcp\"]\n", reserve(), target)
		return s
	}

	startExit(0, []int{0, 1}, makeExitTun("tun-a", []int{0, 1}, svcA)+makeExitTun("tun-b", []int{0}, svcB)+makeExitTun("tun-c", []int{0}, svcC))
	startExit(1, []int{0, 1, 2}, makeExitTun("tun-a", []int{0, 1}, svcA)+makeExitTun("tun-d", []int{0, 2}, svcD))
	startExit(2, []int{0, 2}, makeExitTun("tun-b", []int{0}, svcB)+makeExitTun("tun-d", []int{0, 2}, svcD))

	// I1 owns Tunnels A (E1+E2), B (E1+E3), C (E1), D (E2+E3).
	uA, uB, uC, uD := reserve(), reserve(), reserve(), reserve()
	buildI1 := func(cName string) string {
		return fmt.Sprintf(`
schema_version = 2
[node]
id = "i1"
role = "hybrid"
identity_key_file = "unused"
[[peers]]
id = "e1"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[peers]]
id = "e2"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[peers]]
id = "e3"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[tunnels]]
id = "tun-a"
name = "Tunnel A"
mode = "relay"
profile = "low_latency"
[tunnels.policy]
routing = "low_latency"
  [[tunnels.members]]
  peer_id = "e1"
  role = "exit"
  weight = 10
  [[tunnels.members]]
  peer_id = "e2"
  role = "exit"
  weight = 10
  [[tunnels.services]]
  id = "s-a"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-b"
name = "Tunnel B"
mode = "relay"
profile = "bulk"
[tunnels.policy]
routing = "balanced"
  [[tunnels.members]]
  peer_id = "e1"
  role = "exit"
  weight = 10
  [[tunnels.members]]
  peer_id = "e3"
  role = "exit"
  weight = 10
  [[tunnels.services]]
  id = "s-b"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-c"
name = %q
mode = "relay"
  [[tunnels.members]]
  peer_id = "e1"
  role = "exit"
  weight = 10
  [[tunnels.services]]
  id = "s-c"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-d"
name = "Tunnel D"
mode = "relay"
[tunnels.policy]
routing = "standby"
  [[tunnels.members]]
  peer_id = "e2"
  role = "exit"
  weight = 10
  priority = 1
  [[tunnels.members]]
  peer_id = "e3"
  role = "exit"
  weight = 10
  priority = 2
  [[tunnels.services]]
  id = "s-d"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(idE[0].PublicKey()), ePort[0],
			config.FormatPublicKey(idE[1].PublicKey()), ePort[1],
			config.FormatPublicKey(idE[2].PublicKey()), ePort[2],
			uA, svcA, uB, svcB, cName, uC, svcC, uD, svcD)
	}

	nI1, err := New(parseNodeCfg(t, buildI1("Tunnel C v1")), idI[0], Options{})
	if err != nil {
		t.Fatalf("new i1: %v", err)
	}
	release()
	if err := nI1.Start(); err != nil {
		t.Fatalf("start i1: %v", err)
	}
	t.Cleanup(func() { _ = nI1.Stop() })

	// I2 connects ONLY to E1 & E2 (overlapping non-full-mesh); I3 connects ONLY to E2 & E3.
	uI2A := reserve()
	i2TOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "i2"
role = "hybrid"
identity_key_file = "unused"
[[peers]]
id = "e1"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[peers]]
id = "e2"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[tunnels]]
id = "tun-a"
name = "I2 Tunnel A"
mode = "relay"
  [[tunnels.members]]
  peer_id = "e1"
  role = "exit"
  weight = 10
  [[tunnels.members]]
  peer_id = "e2"
  role = "exit"
  weight = 10
  [[tunnels.services]]
  id = "s-a"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(idE[0].PublicKey()), ePort[0],
		config.FormatPublicKey(idE[1].PublicKey()), ePort[1], uI2A, svcA)
	nI2, err := New(parseNodeCfg(t, i2TOML), idI[1], Options{})
	if err != nil {
		t.Fatalf("new i2: %v", err)
	}
	release()
	if err := nI2.Start(); err != nil {
		t.Fatalf("start i2: %v", err)
	}
	t.Cleanup(func() { _ = nI2.Stop() })

	uI3D := reserve()
	i3TOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "i3"
role = "hybrid"
identity_key_file = "unused"
[[peers]]
id = "e2"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[peers]]
id = "e3"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[tunnels]]
id = "tun-d"
name = "I3 Tunnel D"
mode = "relay"
  [[tunnels.members]]
  peer_id = "e2"
  role = "exit"
  weight = 10
  [[tunnels.members]]
  peer_id = "e3"
  role = "exit"
  weight = 10
  [[tunnels.services]]
  id = "s-d"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(idE[1].PublicKey()), ePort[1],
		config.FormatPublicKey(idE[2].PublicKey()), ePort[2], uI3D, svcD)
	nI3, err := New(parseNodeCfg(t, i3TOML), idI[2], Options{})
	if err != nil {
		t.Fatalf("new i3: %v", err)
	}
	release()
	if err := nI3.Start(); err != nil {
		t.Fatalf("start i3: %v", err)
	}
	t.Cleanup(func() { _ = nI3.Stop() })

	// Verify all 3×3 tunnels carry distinct tagged payloads.
	waitPhase06(t, 6*time.Second, func() bool {
		rA, eA := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", uA), "a")
		rB, eB := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", uB), "b")
		rC, eC := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", uC), "c")
		rD, eD := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", uD), "d")
		r2, e2 := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", uI2A), "2")
		r3, e3 := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", uI3D), "3")
		return eA == nil && rA == "A:a" &&
			eB == nil && rB == "B:b" &&
			eC == nil && rC == "C:c" &&
			eD == nil && rD == "D:d" &&
			e2 == nil && r2 == "A:2" &&
			e3 == nil && r3 == "D:3"
	})

	// Open long-lived TCP connections on A and B, then stop, edit, and restart C!
	connA, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", uA), 2*time.Second)
	if err != nil {
		t.Fatalf("dial persistent A: %v", err)
	}
	defer connA.Close()
	connB, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", uB), 2*time.Second)
	if err != nil {
		t.Fatalf("dial persistent B: %v", err)
	}
	defer connB.Close()

	// Stop C, hot-edit C via Reload, and restart C while verifying A and B stay 100% intact.
	if err := nI1.StopTunnel("tun-c"); err != nil {
		t.Fatalf("stop tun-c: %v", err)
	}
	if err := nI1.Reload(parseNodeCfg(t, buildI1("Tunnel C v2"))); err != nil {
		t.Fatalf("reload tun-c: %v", err)
	}
	if err := nI1.StartTunnel("tun-c"); err != nil {
		t.Fatalf("start tun-c: %v", err)
	}

	// Verify persistent streams on A and B had ZERO resets and exact data integrity.
	for _, tc := range []struct {
		c    net.Conn
		want string
	}{
		{connA, "A:still-alive"},
		{connB, "B:still-alive"},
	} {
		_ = tc.c.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := tc.c.Write([]byte("still-alive")); err != nil {
			t.Fatalf("persistent write failed: %v", err)
		}
		buf := make([]byte, len(tc.want))
		if _, err := io.ReadFull(tc.c, buf); err != nil {
			t.Fatalf("persistent read failed (stream reset!): %v", err)
		}
		if string(buf) != tc.want {
			t.Fatalf("persistent echo = %q, want %q", string(buf), tc.want)
		}
	}
}

// TestPhase11ControlledChaosLaneCutRecovery runs a seeded, monotonic-clock
// controlled chaos experiment cutting live lanes mid-stream and re-joining
// replacements, proving 0 TCP resets, exact SHA-256 integrity, and p99 < 2s.
// Set MARMOT_CHAOS_CUTS=100 for the full 100-cut laboratory profile.
func TestPhase11ControlledChaosLaneCutRecovery(t *testing.T) {
	cuts := 20
	if env := os.Getenv("MARMOT_CHAOS_CUTS"); env != "" {
		if n, err := strconv.Atoi(env); err == nil && n > 0 {
			cuts = n
		}
	}
	const seed uint64 = 20261217
	rng := rand.New(rand.NewPCG(seed, seed^0x55aa))

	idA, _ := crypto.GenerateIdentity()
	idB, _ := crypto.GenerateIdentity()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	peers, err := session.NewPeerKeys(map[core.NodeID]ed25519.PublicKey{"a": idA.PublicKey()})
	if err != nil {
		t.Fatal(err)
	}
	acc, err := session.NewAcceptor(session.AcceptorConfig{
		Local:     idB,
		Peers:     peers,
		Caps:      crypto.CapMultipath | crypto.CapUDP,
		OnSession: func(session.PeerSession) {},
		Conn: session.ConnConfig{
			Role:          session.Responder,
			SendBuffer:    2 << 20,
			ProbeInterval: 100 * time.Millisecond,
			DeadAfter:     2 * time.Second,
			ResumeTimeout: 5 * time.Second,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = acc.Close() })

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				_ = acc.Handle(context.Background(), conn, session.PathMeta{Transport: "tcp", Remote: conn.RemoteAddr().String()})
			}(c)
		}
	}()

	dialRaw := func() net.Conn {
		c, err := net.DialTimeout("tcp", ln.Addr().String(), 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	c0 := dialRaw()
	c1 := dialRaw()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sessA, err := session.Dial(ctx, session.DialConfig{
		Local:   idA,
		LocalID: "a",
		Peer:    "b",
		PeerKey: idB.PublicKey(),
		Caps:    crypto.CapMultipath | crypto.CapUDP,
		Conn: session.ConnConfig{
			Role:              session.Initiator,
			SendBuffer:        2 << 20,
			ProbeInterval:     100 * time.Millisecond,
			DeadAfter:         2 * time.Second,
			ResumeTimeout:     5 * time.Second,
			TargetActiveLanes: 2,
		},
	}, c0, session.PathMeta{Transport: "tcp", Local: "a", Remote: "lane-0"})
	if err != nil {
		t.Fatalf("dial chaos session: %v", err)
	}
	t.Cleanup(func() { _ = sessA.Close() })
	if err := sessA.Join(ctx, c1, session.PathMeta{Transport: "tcp", Local: "a", Remote: "lane-1"}, false); err != nil {
		t.Fatalf("join lane 1: %v", err)
	}

	// Echo server on acceptor's session.
	var sessB session.PeerSession
	waitPhase06(t, 3*time.Second, func() bool {
		ss := acc.Sessions()
		if len(ss) > 0 {
			sessB = ss[0]
			return true
		}
		return false
	})
	go func() {
		st, _, err := sessB.AcceptStream(ctx)
		if err != nil {
			return
		}
		defer st.Close()
		_, _ = st.Write([]byte{frame.ReplyOK})
		_, _ = io.Copy(st, st)
	}()

	st, err := sessA.OpenStream(ctx, frame.StreamHeader{
		Proto:      core.ProtoTCP,
		Class:      core.ClassTunneled,
		TargetPort: 443,
		Client:     parseAP("127.0.0.1:4444"),
	})
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	defer st.Close()
	if err := st.(interface{ AwaitReply(context.Context) error }).AwaitReply(ctx); err != nil {
		t.Fatalf("await reply: %v", err)
	}

	liveConns := []net.Conn{c0, c1}
	latencies := make([]time.Duration, 0, cuts)
	sentHash := sha256.New()
	recvHash := sha256.New()

	for i := range cuts {
		// Pre-fault traffic proof before cutting!
		msg := bytes.Repeat([]byte{byte('a' + (i % 26))}, 4096)
		if _, err := st.Write(msg); err != nil {
			t.Fatalf("cut %d pre-fault write: %v", i, err)
		}
		sentHash.Write(msg)
		rb := make([]byte, len(msg))
		if _, err := io.ReadFull(st, rb); err != nil {
			t.Fatalf("cut %d pre-fault read: %v", i, err)
		}
		recvHash.Write(rb)

		// Randomly kill one of the two live lanes and measure monotonic recovery.
		victim := rng.IntN(len(liveConns))
		t0 := time.Now()
		_ = liveConns[victim].Close()

		// Send probe immediately on the surviving lane (zero reset required).
		probe := bytes.Repeat([]byte{byte('A' + (i % 26))}, 4096)
		if _, err := st.Write(probe); err != nil {
			t.Fatalf("cut %d post-cut write failed (reset!): %v", i, err)
		}
		sentHash.Write(probe)
		if _, err := io.ReadFull(st, rb); err != nil {
			t.Fatalf("cut %d post-cut read failed (reset!): %v", i, err)
		}
		recvHash.Write(rb)
		latencies = append(latencies, time.Since(t0))

		// Re-join replacement lane to restore 2-lane redundancy before next cut.
		repl := dialRaw()
		if err := sessA.Join(ctx, repl, session.PathMeta{Transport: "tcp", Local: "a", Remote: fmt.Sprintf("lane-r-%d", i)}, false); err != nil {
			t.Fatalf("cut %d rejoin replacement: %v", i, err)
		}
		liveConns[victim] = repl
	}

	if !bytes.Equal(sentHash.Sum(nil), recvHash.Sum(nil)) {
		t.Fatal("end-to-end SHA-256 mismatch across controlled lane cuts")
	}
	rep := chaosReport{
		Scenario:    "controlled_lane_cut_zero_reset",
		Seed:        seed,
		SampleCount: cuts,
		Successes:   len(latencies),
		Failures:    0,
		Resets:      0,
		P50Ms:       percentileMs(latencies, 0.50),
		P95Ms:       percentileMs(latencies, 0.95),
		P99Ms:       percentileMs(latencies, 0.99),
		MaxMs:       percentileMs(latencies, 1.00),
		Passed:      percentileMs(latencies, 0.99) < 2000.0,
	}
	if !rep.Passed {
		t.Fatalf("lane-cut recovery p99=%.2fms exceeded 2000ms SLO", rep.P99Ms)
	}
	t.Logf("CHAOS_REPORT: %+v", rep)
	if outPath := os.Getenv("MARMOT_CHAOS_REPORT"); outPath != "" {
		if b, err := json.MarshalIndent(rep, "", "  "); err == nil {
			_ = os.WriteFile(outPath, b, 0o600)
		}
	}
}

func parseAP(s string) netip.AddrPort { return netip.MustParseAddrPort(s) }
