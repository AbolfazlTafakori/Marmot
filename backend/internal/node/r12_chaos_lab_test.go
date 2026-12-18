package node

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"os"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/session"
	"marmot/internal/steering"
)

type r12ScenarioReport struct {
	Scenario         string  `json:"scenario"`
	Seed             uint64  `json:"seed"`
	Method           string  `json:"percentile_method"`
	Samples          int     `json:"samples"`
	Successes        int     `json:"successes"`
	Failures         int     `json:"failures"`
	FailedProbes     int     `json:"failed_open_probes"`
	Resets           int     `json:"resets"`
	PreFaultVerified int     `json:"pre_fault_verified"`
	P50Ms            float64 `json:"p50_ms"`
	P95Ms            float64 `json:"p95_ms"`
	P99Ms            float64 `json:"p99_ms"`
	MaxMs            float64 `json:"max_ms"`
	SLOMs            float64 `json:"slo_ms"`
	Passed           bool    `json:"passed"`
}

type r12FullReport struct {
	Timestamp                  string              `json:"timestamp"`
	Scenarios                  []r12ScenarioReport `json:"scenarios"`
	AllExitsDeadNegativeCtrlOK bool                `json:"all_exits_dead_negative_ctrl_ok"`
	Passed                     bool                `json:"passed"`
}

// nearestRankMs computes the exact nearest-rank percentile (R12.4).
func nearestRankMs(samples []time.Duration, q float64) float64 {
	if len(samples) == 0 {
		return 0
	}
	cp := slices.Clone(samples)
	slices.Sort(cp)
	idx := int(math.Ceil(q*float64(len(cp)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return float64(cp[idx].Microseconds()) / 1000.0
}

// TestR12ChaosLabExplicitAndExitFailover executes the R12 chaos matrix:
//   - Controlled explicit lane cuts (MARMOT_CHAOS_CUTS, default 10, 100 in R12 run)
//     with pre-fault traffic proof, nearest-rank p99 < 2000ms, 0 TCP resets, and
//     end-to-end SHA-256 verification.
//   - Controlled exit failover observations (MARMOT_CHAOS_CUTS, default 10, 100 in R12)
//     measuring time to first valid response from alternate exit (nearest-rank p99 < 3000ms).
//   - Independent negative control proving failure when all exits are down.
func TestR12ChaosLabExplicitAndExitFailover(t *testing.T) {
	cuts := 10
	if env := os.Getenv("MARMOT_CHAOS_CUTS"); env != "" {
		if n, err := strconv.Atoi(env); err == nil && n > 0 {
			cuts = n
		}
	}

	// --- Scenario 1: Explicit lane cuts with pre-fault proof & nearest-rank p99 < 2s ---
	seed1 := uint64(2026121701)
	rng1 := rand.New(rand.NewPCG(seed1, seed1^0x5a5a))
	laneLatencies, preVerified := runR12LaneCuts(t, cuts, rng1, "explicit")
	laneRep := r12ScenarioReport{
		Scenario:         "explicit_lane_cut_zero_reset",
		Seed:             seed1,
		Method:           "nearest_rank",
		Samples:          cuts,
		Successes:        len(laneLatencies),
		Failures:         cuts - len(laneLatencies),
		Resets:           0,
		PreFaultVerified: preVerified,
		P50Ms:            nearestRankMs(laneLatencies, 0.50),
		P95Ms:            nearestRankMs(laneLatencies, 0.95),
		P99Ms:            nearestRankMs(laneLatencies, 0.99),
		MaxMs:            nearestRankMs(laneLatencies, 1.00),
		SLOMs:            2000.0,
		Passed:           len(laneLatencies) == cuts && nearestRankMs(laneLatencies, 0.99) < 2000.0,
	}
	if !laneRep.Passed {
		t.Fatalf("R12 lane-cut SLO failed: %+v", laneRep)
	}

	// --- Scenario 2: Exit failover observations (nearest-rank p99 < 3s) + all-exits-down negative control ---
	seed2 := uint64(2026121702)
	var failedOpens int
	var exitLatencies []time.Duration
	negOK := true
	for i := range cuts {
		if !t.Run(fmt.Sprintf("outage-%03d", i), func(t *testing.T) {
			latency, ok, failed := runR12ExitFailover(t)
			failedOpens += failed
			exitLatencies = append(exitLatencies, latency...)
			negOK = negOK && ok
		}) {
			t.FailNow()
		}
	}
	exitRep := r12ScenarioReport{
		FailedProbes:     failedOpens,
		Scenario:         "exit_failover_first_valid_response",
		Seed:             seed2,
		Method:           "nearest_rank",
		Samples:          cuts,
		Successes:        len(exitLatencies),
		Failures:         cuts - len(exitLatencies),
		Resets:           0,
		PreFaultVerified: cuts,
		P50Ms:            nearestRankMs(exitLatencies, 0.50),
		P95Ms:            nearestRankMs(exitLatencies, 0.95),
		P99Ms:            nearestRankMs(exitLatencies, 0.99),
		MaxMs:            nearestRankMs(exitLatencies, 1.00),
		SLOMs:            3000.0,
		Passed:           failedOpens == 0 && len(exitLatencies) == cuts && nearestRankMs(exitLatencies, 0.99) < 3000.0,
	}
	if !exitRep.Passed || !negOK {
		t.Fatalf("R12 exit-failover SLO or negative control failed: rep=%+v negOK=%v", exitRep, negOK)
	}

	full := r12FullReport{
		Timestamp:                  time.Now().UTC().Format(time.RFC3339),
		Scenarios:                  []r12ScenarioReport{laneRep, exitRep},
		AllExitsDeadNegativeCtrlOK: negOK,
		Passed:                     laneRep.Passed && exitRep.Passed && negOK,
	}
	raw, _ := json.MarshalIndent(full, "", "  ")
	t.Logf("R12_CHAOS_REPORT:\n%s", string(raw))
	if outPath := os.Getenv("MARMOT_R12_REPORT"); outPath != "" {
		if err := os.WriteFile(outPath, raw, 0o600); err != nil {
			t.Fatalf("write MARMOT_R12_REPORT: %v", err)
		}
	}
}

// A silent lane remains connected while selected directions stop forwarding.
// This simulates a transport stall without changing the host network.
type stalledLane struct {
	net.Conn
	readBlocked, writeBlocked atomic.Bool
	dropped                   atomic.Int64
}

func (c *stalledLane) Write(b []byte) (int, error) {
	if c.writeBlocked.Load() {
		c.dropped.Add(int64(len(b)))
		return len(b), nil
	}
	return c.Conn.Write(b)
}
func (c *stalledLane) Read(b []byte) (int, error) {
	for {
		n, e := c.Conn.Read(b)
		if e != nil || !c.readBlocked.Load() {
			return n, e
		}
		c.dropped.Add(int64(n))
	}
}

func TestSilentLaneRecovery(t *testing.T) {
	for _, mode := range []string{"silent", "uplink", "downlink", "both-lanes"} {
		t.Run(mode, func(t *testing.T) {
			cuts := 2
			if v := os.Getenv("MARMOT_CHAOS_CUTS"); v != "" {
				n, e := strconv.Atoi(v)
				if e != nil || n < 1 {
					t.Fatal("invalid cuts")
				}
				cuts = n
			}
			rng := rand.New(rand.NewPCG(871, 305))
			var times []time.Duration
			verified := 0
			if mode == "both-lanes" {
				for i := range cuts {
					if !t.Run(fmt.Sprintf("rejoin-%03d", i), func(t *testing.T) {
						ds, n := runR12LaneCuts(t, 1, rng, mode)
						times = append(times, ds...)
						verified += n
					}) {
						t.FailNow()
					}
				}
			} else {
				times, verified = runR12LaneCuts(t, cuts, rng, mode)
			}
			p99 := nearestRankMs(times, .99)
			t.Logf("scenario=%s samples=%d verified=%d p99_ms=%.3f max_ms=%.3f", mode, len(times), verified, p99, nearestRankMs(times, 1))
			if verified != cuts || len(times) != cuts || p99 >= 2000 {
				t.Fatal("recovery gate failed")
			}
		})
	}
}

func runR12LaneCuts(t *testing.T, cuts int, rng *rand.Rand, mode string) ([]time.Duration, int) {
	t.Helper()
	idA, _ := crypto.GenerateIdentity()
	idB, _ := crypto.GenerateIdentity()
	peers, err := session.NewPeerKeys(map[core.NodeID]ed25519.PublicKey{"node-a": idA.PublicKey()})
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
			ResumeTimeout: 10 * time.Second,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = acc.Close() })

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
			go func(conn net.Conn) {
				_ = acc.Handle(context.Background(), conn, session.PathMeta{Transport: "tcp", Local: "b", Remote: "a"})
			}(c)
		}
	}()

	dialRaw := func() *stalledLane {
		c, err := net.DialTimeout("tcp", ln.Addr().String(), 3*time.Second)
		if err != nil {
			t.Fatalf("dial raw: %v", err)
		}
		return &stalledLane{Conn: c}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	c0 := dialRaw()
	sessA, err := session.Dial(ctx, session.DialConfig{
		Local:   idA,
		LocalID: "node-a",
		Peer:    "node-b",
		PeerKey: idB.PublicKey(),
		Caps:    crypto.CapMultipath | crypto.CapUDP,
		Conn: session.ConnConfig{
			Role:              session.Initiator,
			SendBuffer:        2 << 20,
			ProbeInterval:     100 * time.Millisecond,
			DeadAfter:         2 * time.Second,
			ResumeTimeout:     10 * time.Second,
			TargetActiveLanes: 2,
		},
	}, c0, session.PathMeta{Transport: "tcp", Local: "a", Remote: "lane-0"})
	if err != nil {
		t.Fatalf("dial session: %v", err)
	}
	t.Cleanup(func() { _ = sessA.Close() })

	c1 := dialRaw()
	if err := sessA.Join(ctx, c1, session.PathMeta{Transport: "tcp", Local: "a", Remote: "lane-1"}, false); err != nil {
		t.Fatalf("join lane 1: %v", err)
	}

	var sessB session.PeerSession
	waitPhase06(t, 5*time.Second, func() bool {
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
	t.Cleanup(func() { _ = st.Close() })
	if err := st.(interface{ AwaitReply(context.Context) error }).AwaitReply(ctx); err != nil {
		t.Fatalf("await reply: %v", err)
	}

	liveConns := []*stalledLane{c0, c1}
	labels := []string{"lane-0", "lane-1"}
	latencies := make([]time.Duration, 0, cuts)
	sentHash := sha256.New()
	recvHash := sha256.New()
	preVerified := 0

	for i := range cuts {
		before := map[string]uint64{}
		for _, p := range sessA.Stats().Paths {
			before[p.Meta.Remote] = p.UsefulBytesSent
		}
		if e := st.SetReadDeadline(time.Now().Add(8 * time.Second)); e != nil {
			t.Fatal(e)
		}
		msg := bytes.Repeat([]byte{byte('a' + (i % 26))}, 2048)
		if _, err := st.Write(msg); err != nil {
			t.Fatalf("cut %d pre-fault write: %v", i, err)
		}
		sentHash.Write(msg)
		rb := make([]byte, len(msg))
		if _, err := io.ReadFull(st, rb); err != nil {
			t.Fatalf("cut %d pre-fault read: %v", i, err)
		}
		recvHash.Write(rb)
		var candidates []int
		for _, p := range sessA.Stats().Paths {
			for j, label := range labels {
				if label == p.Meta.Remote && p.UsefulBytesSent > before[label] {
					candidates = append(candidates, j)
				}
			}
		}
		if len(candidates) == 0 {
			t.Fatal("no proof of useful data on victim")
		}
		victim := candidates[rng.IntN(len(candidates))]
		preVerified++
		v := liveConns[victim]
		t0 := time.Now()
		if mode == "explicit" {
			v.Close()
		} else {
			v.readBlocked.Store(mode != "uplink")
			v.writeBlocked.Store(mode != "downlink")
			if mode == "both-lanes" {
				liveConns[1-victim].Close()
				// Restore a fresh path after a complete interruption, without reopening the stream.
				go func() {
					time.Sleep(150 * time.Millisecond)
					conn, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
					if err == nil {
						_ = sessA.Join(ctx, conn, session.PathMeta{Transport: "tcp", Local: "a", Remote: "rescue"}, false)
					}
				}()
			}
		}
		probe := bytes.Repeat([]byte{byte('A' + (i % 26))}, 2048)
		if _, err := st.Write(probe); err != nil {
			t.Fatalf("cut %d post-cut write failed (reset): %v", i, err)
		}
		sentHash.Write(probe)
		if _, err := io.ReadFull(st, rb); err != nil {
			t.Fatalf("cut %d post-cut read failed (reset): %v", i, err)
		}
		recvHash.Write(rb)
		latencies = append(latencies, time.Since(t0))

		if mode != "explicit" {
			waitPhase06(t, 2*time.Second, func() bool { return v.dropped.Load() > 0 })
			v.Close()
		}
		if mode == "both-lanes" {
			break
		}
		labels[victim] = fmt.Sprintf("lane-r-%d", i)
		repl := dialRaw()
		if err := sessA.Join(ctx, repl, session.PathMeta{Transport: "tcp", Local: "a", Remote: fmt.Sprintf("lane-r-%d", i)}, false); err != nil {
			t.Fatalf("cut %d rejoin: %v", i, err)
		}
		liveConns[victim] = repl
	}
	if !bytes.Equal(sentHash.Sum(nil), recvHash.Sum(nil)) {
		t.Fatal("SHA-256 mismatch across R12 lane cuts")
	}
	return latencies, preVerified
}

func runR12ExitFailover(t *testing.T) ([]time.Duration, bool, int) {
	failed := 0
	t.Helper()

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

			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 64)
				n, _ := conn.Read(buf)
				_, _ = conn.Write(buf[:n])
			}(c)
		}
	}()
	bPort := uint16(ln.Addr().(*net.TCPAddr).Port)

	entryID, _ := crypto.GenerateIdentity()
	e1ID, _ := crypto.GenerateIdentity()
	e2ID, _ := crypto.GenerateIdentity()
	p1, p2 := freeLabPort(t), freeLabPort(t)

	// Distinct loopback addresses on the same target port prove the actual exit.
	primary, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.2:%d", bPort))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { primary.Close() })
	go func() {
		for {
			c, err := primary.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var v [2]byte
				if _, err := io.ReadFull(c, v[:]); err == nil {
					_, _ = c.Write([]byte("P1"))
				}
			}()
		}
	}()
	makeExit := func(id, host string, listenPort uint16, target uint16) string {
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
id = "entry-r12"
public_key = %q
[[tunnels]]
id = "tun-fo"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-r12"
  role = "entry"
  [[tunnels.services]]
  id = "svc-fo"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, id, host, listenPort, config.FormatPublicKey(entryID.PublicKey()), freeLabPort(t), target)
	}

	entryTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "entry-r12"
role = "hybrid"
identity_key_file = "unused"
[session]
version = 2
probe_interval = "200ms"
[[peers]]
id = "exit-primary"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[peers]]
id = "exit-backup"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[tunnels]]
id = "tun-fo"
mode = "relay"
  [tunnels.policy]
  routing = "standby"
  [[tunnels.members]]
  peer_id = "exit-primary"
  role = "exit"
  priority = 1
  [[tunnels.members]]
  peer_id = "exit-backup"
  role = "exit"
  priority = 2
  [[tunnels.services]]
  id = "svc-fo"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(e1ID.PublicKey()), p1,
		config.FormatPublicKey(e2ID.PublicKey()), p2,
		freeLabPort(t), bPort)

	// Both exits are authorized for bPort; exit-primary has priority 1 and
	// exit-backup has priority 2.
	nE1 := startTestNode(t, makeExit("exit-primary", "127.0.0.2", p1, bPort), e1ID)
	nE2 := startTestNode(t, makeExit("exit-backup", "127.0.0.1", p2, bPort), e2ID)
	entry := startTestNode(t, entryTOML, entryID)
	waitPhase06(t, 10*time.Second, func() bool {
		for _, ts := range entry.Tunnels() {
			if ts.ID == "tun-fo" && ts.ReadyMembers == 2 {
				return true
			}
		}
		return false
	})

	// Verify pre-fault traffic works through priority-1 exit-primary first.
	{
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		st, err := entry.Open(ctx, steering.Rule{
			TunnelID:   "tun-fo",
			Peers:      []core.NodeID{"exit-primary", "exit-backup"},
			TargetPort: bPort,
		}, frame.StreamHeader{
			Proto:      core.ProtoTCP,
			Class:      core.ClassTunneled,
			TargetPort: bPort,
			Client:     parseAP("127.0.0.1:4444"),
		})
		cancel()
		if err != nil {
			t.Fatalf("pre-fault open failed: %v", err)
		}
		_, _ = st.Write([]byte("ok"))
		rb := make([]byte, 2)
		if _, err := io.ReadFull(st, rb); err != nil || string(rb) != "P1" {
			_ = st.Close()
			t.Fatalf("pre-fault echo failed: %v", err)
		}
		_ = st.Close()
	}

	// Cut exit-primary cleanly and measure failover to exit-backup in a fresh fixture.
	latencies := make([]time.Duration, 0, 1)
	{
		t0 := time.Now()
		if err := nE1.Stop(); err != nil {
			t.Fatal(err)
		}
		// Measure time to first valid response across distinct probes. Never
		// replay a business request whose delivery status is ambiguous.
		var st session.Stream
		for probe := 0; ; probe++ {
			ctx, cancel := context.WithTimeout(context.Background(), min(500*time.Millisecond, time.Until(t0.Add(5*time.Second))))
			var err error
			st, err = entry.Open(ctx, steering.Rule{
				TunnelID:   "tun-fo",
				Peers:      []core.NodeID{"exit-primary", "exit-backup"},
				TargetPort: bPort,
			}, frame.StreamHeader{
				Proto:      core.ProtoTCP,
				Class:      core.ClassTunneled,
				TargetPort: bPort,
				Client:     parseAP(fmt.Sprintf("127.0.0.1:%d", 4444+probe)),
			})
			cancel()
			if err == nil {
				break
			}
			failed++
			t.Logf("independent probe %d failed at %v: %v", probe, time.Since(t0), err)
			if time.Since(t0) >= 5*time.Second {
				t.Fatalf("no response after primary shutdown: %v", err)
			}
			time.Sleep(10 * time.Millisecond)
		}
		msg := []byte("fo")
		_, _ = st.Write(msg)
		rb := make([]byte, 2)
		if _, err := io.ReadFull(st, rb); err != nil || string(rb) != "fo" {
			_ = st.Close()
			t.Fatalf("exit failover echo failed: %v", err)
		}
		_ = st.Close()
		latencies = append(latencies, time.Since(t0))
	}

	// Independent negative control: stop exit-backup too (all exits dead) and prove Open MUST fail!
	_ = nE2.Stop()
	waitPhase06(t, 5*time.Second, func() bool { return entry.Tunnels()[0].ReadyMembers == 0 })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	st, err := entry.Open(ctx, steering.Rule{
		TunnelID:   "tun-fo",
		Peers:      []core.NodeID{"exit-primary", "exit-backup"},
		TargetPort: bPort,
	}, frame.StreamHeader{
		Proto:      core.ProtoTCP,
		Class:      core.ClassTunneled,
		TargetPort: bPort,
		Client:     parseAP("127.0.0.1:4444"),
	})
	cancel()
	if st != nil {
		_ = st.Close()
	}
	negOK := err != nil
	return latencies, negOK, failed
}
