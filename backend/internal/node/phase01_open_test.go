package node

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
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

func startTestNode(t *testing.T, tomlCfg string, id *crypto.Identity) *Node {
	t.Helper()
	n, err := New(parse(t, tomlCfg), id, Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Stop() })
	return n
}

func waitPeersReady(t *testing.T, n *Node, peers []core.NodeID, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ready := map[core.NodeID]bool{}
		for _, p := range n.Snapshot().Peers {
			if p.State == PeerUp {
				ready[p.ID] = true
			}
		}
		all := true
		for _, id := range peers {
			if !ready[id] {
				all = false
				break
			}
		}
		if all {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("peers %v did not become ready within %v: %+v", peers, timeout, n.Snapshot().Peers)
}

// TestPhase01OpenFailoverWhenFirstBackendRefuses verifies Section 4.1:
// when E1 has a live tunnel session whose local backend refuses connections
// while E2's backend is healthy, Node.Open must observe the real target reply
// from E1 and fail over to E2 rather than returning a broken stream to E1.
// Also verifies per-port failure isolation (a second healthy port on E1 still works).
func TestPhase01OpenFailoverWhenFirstBackendRefuses(t *testing.T) {
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echoLn.Close()
	echoPort := uint16(echoLn.Addr().(*net.TCPAddr).Port)

	var e2Accepts atomic.Int64
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			e2Accepts.Add(1)
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	// Server-first backend on E1 (127.0.0.2) on a DIFFERENT port to prove
	// per-port failure isolation AND server-first greeting delivery.
	sfLn, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		t.Skipf("127.0.0.2 loopback unavailable: %v", err)
	}
	defer sfLn.Close()
	sfPort := uint16(sfLn.Addr().(*net.TCPAddr).Port)
	go func() {
		for {
			c, err := sfLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = conn.Write([]byte("SSH-2.0-MarmotServerFirst\r\n"))
			}(c)
		}
	}()

	e1ID, _ := crypto.GenerateIdentity()
	e2ID, _ := crypto.GenerateIdentity()
	i1ID, _ := crypto.GenerateIdentity()

	e1Port := freePort(t)
	e2Port := freePort(t)

	e1TOML := fmt.Sprintf(`
[node]
id = "exit-1"
identity_key_file = "unused"
[[transport_listen]]
transport = "tcp"
port = %d
[panel_integration]
target_host = "127.0.0.2"
preserve_client_ip = "none"
[[peers]]
id = "entry-1"
public_key = %q
`, e1Port, config.FormatPublicKey(i1ID.PublicKey()))

	e2TOML := fmt.Sprintf(`
[node]
id = "exit-2"
identity_key_file = "unused"
[[transport_listen]]
transport = "tcp"
port = %d
[panel_integration]
target_host = "127.0.0.1"
preserve_client_ip = "none"
[[peers]]
id = "entry-1"
public_key = %q
`, e2Port, config.FormatPublicKey(i1ID.PublicKey()))

	i1TOML := fmt.Sprintf(`
[node]
id = "entry-1"
identity_key_file = "unused"
[session]
version = 2
probe_interval = "200ms"
[[peers]]
id = "exit-1"
public_key = %q
weight = 100
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[peers]]
id = "exit-2"
public_key = %q
weight = 1
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
`, config.FormatPublicKey(e1ID.PublicKey()), e1Port, config.FormatPublicKey(e2ID.PublicKey()), e2Port)

	_ = startTestNode(t, e1TOML, e1ID)
	_ = startTestNode(t, e2TOML, e2ID)
	i1 := startTestNode(t, i1TOML, i1ID)

	waitPeersReady(t, i1, []core.NodeID{"exit-1", "exit-2"}, 10*time.Second)

	rule := steering.Rule{
		Port:       echoPort,
		TargetPort: echoPort,
		Class:      core.ClassTunneled,
		Protos:     []core.Proto{core.ProtoTCP},
		Peers:      []core.NodeID{"exit-1", "exit-2"},
	}
	h := frame.StreamHeader{
		Proto:      core.ProtoTCP,
		Class:      core.ClassTunneled,
		TargetPort: echoPort,
		Client:     netip.MustParseAddrPort("203.0.113.10:40000"),
	}

	for attempt := range 5 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		st, err := i1.Open(ctx, rule, h)
		cancel()
		if err != nil {
			t.Fatalf("attempt %d: Node.Open failed instead of failing over to exit-2: %v", attempt, err)
		}
		if _, err := st.Write([]byte("ping-failover")); err != nil {
			_ = st.Close()
			t.Fatalf("attempt %d: write failed: %v", attempt, err)
		}
		got := make([]byte, len("ping-failover"))
		if _, err := io.ReadFull(st, got); err != nil {
			_ = st.Close()
			t.Fatalf("attempt %d: read failed: %v", attempt, err)
		}
		_ = st.Close()
		if string(got) != "ping-failover" {
			t.Fatalf("attempt %d: echo mismatch: got %q", attempt, got)
		}
	}
	if e2Accepts.Load() != 5 {
		t.Fatalf("expected exit-2 accepts == 5, got %d", e2Accepts.Load())
	}

	// Per-port isolation + server-first protocol: exit-1 must still serve sfPort cleanly.
	sfRule := steering.Rule{
		Port:       sfPort,
		TargetPort: sfPort,
		Class:      core.ClassTunneled,
		Protos:     []core.Proto{core.ProtoTCP},
		Peers:      []core.NodeID{"exit-1"},
	}
	sfHdr := frame.StreamHeader{
		Proto:      core.ProtoTCP,
		Class:      core.ClassTunneled,
		TargetPort: sfPort,
		Client:     netip.MustParseAddrPort("203.0.113.10:40001"),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	st, err := i1.Open(ctx, sfRule, sfHdr)
	cancel()
	if err != nil {
		t.Fatalf("server-first port on exit-1 failed after echoPort refusal: %v", err)
	}
	defer st.Close()
	wantBanner := "SSH-2.0-MarmotServerFirst\r\n"
	banner := make([]byte, len(wantBanner))
	if _, err := io.ReadFull(st, banner); err != nil || string(banner) != wantBanner {
		t.Fatalf("server-first banner got %q err %v", banner, err)
	}
}

// TestPhase01HalfCloseEndToEndWithShaping verifies Section 4.1.1 end to end:
// client writes request + CloseWrite(), server waits for EOF then sends 256 KiB
// through steering countedConn + node shapedStream (quota & rate active) + v2
// mpStream + forwarder core.Pipe.
func TestPhase01HalfCloseEndToEndWithShaping(t *testing.T) {
	wantResp := bytes.Repeat([]byte("marmot-e2e-halfclose-payload-012"), 8192) // 256 KiB
	srvLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srvLn.Close()
	srvPort := uint16(srvLn.Addr().(*net.TCPAddr).Port)

	srvErr := make(chan error, 1)
	go func() {
		c, err := srvLn.Accept()
		if err != nil {
			srvErr <- err
			return
		}
		defer c.Close()
		req, err := io.ReadAll(c)
		if err != nil {
			srvErr <- err
			return
		}
		if string(req) != "request-then-closewrite" {
			srvErr <- fmt.Errorf("unexpected req %q", req)
			return
		}
		_, err = c.Write(wantResp)
		srvErr <- err
	}()

	iranID, _ := crypto.GenerateIdentity()
	kharejID, _ := crypto.GenerateIdentity()
	interPort := freePort(t)
	userPort := freePort(t)

	kharejTOML := fmt.Sprintf(`
[node]
id = "hc-kharej"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "hc-iran"
public_key = %q
`, interPort, config.FormatPublicKey(iranID.PublicKey()))

	iranTOML := fmt.Sprintf(`
[node]
id = "hc-iran"
identity_key_file = "unused"
[steering]
tunneled_ports = [%d]
protocols = ["tcp"]
[steering.port_map]
%d = %d
[steering.port_quota]
%d = "10MiB"
[steering.port_rate_bps]
%d = "20MiB"
[session]
version = 2
probe_interval = "200ms"
[[peers]]
id = "hc-kharej"
public_key = %q
quota = "10MiB"
rate_bps = "20MiB"
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
`, userPort, userPort, srvPort, userPort, userPort, config.FormatPublicKey(kharejID.PublicKey()), interPort)

	_ = startTestNode(t, kharejTOML, kharejID)
	iran := startTestNode(t, iranTOML, iranID)
	waitPeersReady(t, iran, []core.NodeID{"hc-kharej"}, 10*time.Second)

	cli, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", userPort), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	_ = cli.SetDeadline(time.Now().Add(10 * time.Second))

	if _, err := cli.Write([]byte("request-then-closewrite")); err != nil {
		t.Fatal(err)
	}
	if err := cli.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(cli)
	if err != nil {
		t.Fatalf("read after CloseWrite failed: %v (got %d/%d bytes)", err, len(got), len(wantResp))
	}
	if !bytes.Equal(got, wantResp) {
		t.Fatalf("half-close response mismatch: got %d bytes, want %d bytes", len(got), len(wantResp))
	}
	if err := <-srvErr; err != nil {
		t.Fatalf("backend error: %v", err)
	}
}

// fakePeerSession is a deterministic in-process PeerSession for testing
// Section 4.1, 4.1.1, and 4.2 edge cases (policy denial, ambiguous reply loss,
// cancellation, unready direct vs healthy relay, and multi-session weighting).
type fakePeerSession struct {
	session.PeerSession
	peer     core.NodeID
	role     session.Role
	started  time.Time
	stats    session.ConnStats
	caps     uint32
	done     chan struct{}
	openFunc func(ctx context.Context, h frame.StreamHeader) (session.Stream, error)
}

func (f *fakePeerSession) OpenStream(ctx context.Context, h frame.StreamHeader) (session.Stream, error) {
	if f.openFunc != nil {
		return f.openFunc(ctx, h)
	}
	return nil, errors.New("not implemented")
}
func (f *fakePeerSession) AcceptStream(context.Context) (session.Stream, frame.StreamHeader, error) {
	return nil, frame.StreamHeader{}, io.EOF
}
func (f *fakePeerSession) Close() error                        { return nil }
func (f *fakePeerSession) ID() crypto.SessionID                { return crypto.SessionID{} }
func (f *fakePeerSession) Peer() core.NodeID                   { return f.peer }
func (f *fakePeerSession) Role() session.Role                  { return f.role }
func (f *fakePeerSession) Version() int                        { return 2 }
func (f *fakePeerSession) Caps() uint32                        { return f.caps }
func (f *fakePeerSession) Started() time.Time                  { return f.started }
func (f *fakePeerSession) NumStreams() int                     { return 0 }
func (f *fakePeerSession) Stats() session.ConnStats            { return f.stats }
func (f *fakePeerSession) Done() <-chan struct{}               { return f.done }
func (f *fakePeerSession) Err() error                          { return nil }
func (f *fakePeerSession) AddPath(any, session.PathMeta) error { return nil }
func (f *fakePeerSession) Rotate(any, session.PathMeta) error  { return nil }
func (f *fakePeerSession) DemotePath(uint64) bool              { return false }
func (f *fakePeerSession) SetPathRanks([]uint64)               {}
func (f *fakePeerSession) SetFEC(int, int)                     {}

type fakeAwaitStream struct {
	awaitFn func(ctx context.Context) error
	closed  atomic.Bool
}

func (s *fakeAwaitStream) Read([]byte) (int, error)         { return 0, io.EOF }
func (s *fakeAwaitStream) Write(b []byte) (int, error)      { return len(b), nil }
func (s *fakeAwaitStream) Close() error                     { s.closed.Store(true); return nil }
func (s *fakeAwaitStream) SetReadDeadline(time.Time) error  { return nil }
func (s *fakeAwaitStream) SetWriteDeadline(time.Time) error { return nil }
func (s *fakeAwaitStream) AwaitReply(ctx context.Context) error {
	if s.awaitFn != nil {
		return s.awaitFn(ctx)
	}
	return nil
}

func readyDirectStats(rtt time.Duration) session.ConnStats {
	return session.ConnStats{
		Ready: true,
		Paths: []session.PathInfo{{ID: 1, Active: true, RTT: rtt, Meta: session.PathMeta{Transport: "tcp"}}},
	}
}

func readyRelayedStats(rtt time.Duration) session.ConnStats {
	return session.ConnStats{
		Ready: true,
		Paths: []session.PathInfo{{ID: 2, Active: true, RTT: rtt, Meta: session.PathMeta{Transport: "relay", Remote: "via:r1"}}},
	}
}

func unreadyDirectStats() session.ConnStats {
	return session.ConnStats{
		Ready: false,
		Paths: []session.PathInfo{{ID: 1, Active: false, Meta: session.PathMeta{Transport: "tcp"}}},
	}
}

func newRoutingTestNode(links map[core.NodeID]*peerLink, weights map[core.NodeID]int, seed uint64) *Node {
	r := rand.New(rand.NewPCG(seed, seed+1))
	n := &Node{
		links:    links,
		weights:  weights,
		policies: map[core.NodeID]*peerPolicy{},
		closed:   map[core.NodeID]byteTotals{},
		picker:   &scheduler.Picker{IntN: r.IntN},
		running:  true,
	}
	return n
}

func linkWithSession(s session.PeerSession) *peerLink {
	l := &peerLink{}
	l.mu.Lock()
	l.sess = s
	l.mu.Unlock()
	return l
}

// TestPhase01PolicyDeniedAndAmbiguousOutcome verifies Sections 4.1 & 4.1.1:
// 1. ReplyDenied on peer A must NOT retry on peer B.
// 2. Ambiguous post-commit reply loss on peer A must NOT auto-retry on peer B.
// 3. Context cancellation during AwaitReply aborts promptly without retrying.
func TestPhase01PolicyDeniedAndAmbiguousOutcome(t *testing.T) {
	var e1Opens, e2Opens atomic.Int64
	done := make(chan struct{})

	// Case 1: ReplyDenied on E1 -> must NOT touch E2.
	s1Denied := &fakePeerSession{
		peer: "e1", role: session.Initiator, stats: readyDirectStats(5 * time.Millisecond), done: done,
		openFunc: func(context.Context, frame.StreamHeader) (session.Stream, error) {
			e1Opens.Add(1)
			return &fakeAwaitStream{awaitFn: func(context.Context) error {
				return &session.ReplyError{Code: frame.ReplyDenied}
			}}, nil
		},
	}
	s2OK := &fakePeerSession{
		peer: "e2", role: session.Initiator, stats: readyDirectStats(10 * time.Millisecond), done: done,
		openFunc: func(context.Context, frame.StreamHeader) (session.Stream, error) {
			e2Opens.Add(1)
			return &fakeAwaitStream{}, nil
		},
	}
	n := newRoutingTestNode(
		map[core.NodeID]*peerLink{"e1": linkWithSession(s1Denied), "e2": linkWithSession(s2OK)},
		map[core.NodeID]int{"e1": 1000, "e2": 1},
		7,
	)
	rule := steering.Rule{Port: 22, TargetPort: 22, Class: core.ClassVIP, Peers: []core.NodeID{"e1", "e2"}}
	hdr := frame.StreamHeader{Proto: core.ProtoTCP, Class: core.ClassVIP, TargetPort: 22}

	_, err := n.Open(context.Background(), rule, hdr)
	if err == nil {
		t.Fatal("expected policy refusal error")
	}
	var re *session.ReplyError
	if !errors.As(err, &re) || re.Code != frame.ReplyDenied {
		t.Fatalf("expected ReplyDenied, got %v", err)
	}
	if e1Opens.Load() != 1 || e2Opens.Load() != 0 {
		t.Fatalf("policy refusal retried on e2: e1=%d e2=%d", e1Opens.Load(), e2Opens.Load())
	}

	// Case 2: Ambiguous outcome (reply lost / EOF after header sent) -> must NOT auto-retry on E2.
	e1Opens.Store(0)
	e2Opens.Store(0)
	s1Ambig := &fakePeerSession{
		peer: "e1", role: session.Initiator, stats: readyDirectStats(5 * time.Millisecond), done: done,
		openFunc: func(context.Context, frame.StreamHeader) (session.Stream, error) {
			e1Opens.Add(1)
			return &fakeAwaitStream{awaitFn: func(context.Context) error {
				return io.ErrUnexpectedEOF
			}}, nil
		},
	}
	n2 := newRoutingTestNode(
		map[core.NodeID]*peerLink{"e1": linkWithSession(s1Ambig), "e2": linkWithSession(s2OK)},
		map[core.NodeID]int{"e1": 1000, "e2": 1},
		7,
	)
	_, err = n2.Open(context.Background(), rule, hdr)
	var oe *OpenError
	if !errors.As(err, &oe) || !oe.Ambiguous() {
		t.Fatalf("expected ambiguous OpenError, got %v", err)
	}
	if e1Opens.Load() != 1 || e2Opens.Load() != 0 {
		t.Fatalf("ambiguous outcome must not auto-retry on e2: e1=%d e2=%d", e1Opens.Load(), e2Opens.Load())
	}

	// Case 3: Cancellation during slow AwaitReply returns promptly.
	e1Opens.Store(0)
	e2Opens.Store(0)
	s1Slow := &fakePeerSession{
		peer: "e1", role: session.Initiator, stats: readyDirectStats(5 * time.Millisecond), done: done,
		openFunc: func(context.Context, frame.StreamHeader) (session.Stream, error) {
			e1Opens.Add(1)
			return &fakeAwaitStream{awaitFn: func(ctx context.Context) error {
				<-ctx.Done()
				return ctx.Err()
			}}, nil
		},
	}
	n3 := newRoutingTestNode(
		map[core.NodeID]*peerLink{"e1": linkWithSession(s1Slow), "e2": linkWithSession(s2OK)},
		map[core.NodeID]int{"e1": 1000, "e2": 1},
		7,
	)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(40*time.Millisecond, cancel)
	start := time.Now()
	_, err = n3.Open(ctx, rule, hdr)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatalf("cancellation took too long: %v", time.Since(start))
	}
	if e2Opens.Load() != 0 {
		t.Fatalf("cancelled Open must not retry on e2: e2=%d", e2Opens.Load())
	}
}

// TestPhase01ReadinessAndMultiSessionWeight verifies Section 4.2:
// 1. An unready direct session is excluded and never hides a healthy relay.
// 2. A peer with multiple ready sessions does not multiply its commercial weight.
func TestPhase01ReadinessAndMultiSessionWeight(t *testing.T) {
	done := make(chan struct{})
	sUnreadyDirect := &fakePeerSession{peer: "p-direct-down", role: session.Initiator, stats: unreadyDirectStats(), done: done}
	sHealthyRelay := &fakePeerSession{peer: "p-relay-ok", role: session.Initiator, stats: readyRelayedStats(40 * time.Millisecond), done: done}

	n := newRoutingTestNode(
		map[core.NodeID]*peerLink{
			"p-direct-down": linkWithSession(sUnreadyDirect),
			"p-relay-ok":    linkWithSession(sHealthyRelay),
		},
		map[core.NodeID]int{"p-direct-down": 100, "p-relay-ok": 1},
		11,
	)
	for _, class := range []core.Class{core.ClassTunneled, core.ClassVIP} {
		got := n.routeSessions(nil, core.ProtoTCP, class)
		if len(got) != 1 || got[0].sess.Peer() != "p-relay-ok" {
			t.Fatalf("%v: expected only p-relay-ok, got %d sessions", class, len(got))
		}
	}

	// Peer with 2 ready sessions (outbound + inbound) vs peer with 1 ready session, equal weights.
	sA1 := &fakePeerSession{peer: "peer-a", role: session.Initiator, stats: readyDirectStats(10 * time.Millisecond), done: done}
	sA2 := &fakePeerSession{peer: "peer-a", role: session.Responder, stats: readyDirectStats(15 * time.Millisecond), done: done}
	ranked, cand, ok, _ := rankPeerSessions([]session.PeerSession{sA2, sA1}, core.ProtoTCP, 1)
	if !ok || len(ranked) != 2 || ranked[0].sess != sA1 || ranked[1].sess != sA2 {
		t.Fatalf("rankPeerSessions expected [outbound, inbound], got ok=%v len=%d", ok, len(ranked))
	}
	if cand.Relayed || cand.RTT != 10*time.Millisecond {
		t.Fatalf("unexpected best candidate: %+v", cand)
	}
}

type probingSession struct {
	*fakePeerSession
	snapshots atomic.Int32
	recoverAt int32
	managed   bool
}

func (s *probingSession) Stats() session.ConnStats {
	if s.snapshots.Add(1) >= s.recoverAt {
		return readyDirectStats(time.Millisecond)
	}
	st := unreadyDirectStats()
	st.Paths[0].Suspect = true
	if s.managed {
		st.Paths[0].Meta.Transport = "managed-tcp"
		st.Paths[0].RTT = 600 * time.Millisecond
	}
	return st
}

func TestWaitBeforeOpenOnly(t *testing.T) {
	for _, mode := range []string{"recover", "managed", "deadline", "permanent", "excluded"} {
		t.Run(mode, func(t *testing.T) {
			var opens atomic.Int32
			s := &probingSession{fakePeerSession: &fakePeerSession{peer: "p", role: session.Initiator, done: make(chan struct{}), openFunc: func(context.Context, frame.StreamHeader) (session.Stream, error) {
				opens.Add(1)
				return &fakeAwaitStream{}, nil
			}}, recoverAt: 100}
			n := newRoutingTestNode(map[core.NodeID]*peerLink{"p": linkWithSession(s)}, map[core.NodeID]int{"p": 1}, 7)
			timeout := time.Second
			peers := []core.NodeID{"p"}
			switch mode {
			case "recover":
				s.recoverAt = 3
			case "managed":
				s.managed, s.recoverAt = true, 7
			case "deadline":
				timeout = time.Millisecond
			case "excluded":
				peers = []core.NodeID{"other"}
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			st, err := n.openStream(ctx, peers, frame.StreamHeader{Proto: core.ProtoTCP, TargetPort: 22}, openOptions{})
			if st != nil {
				defer st.Close()
			}
			if mode == "recover" || mode == "managed" {
				if err != nil || opens.Load() != 1 || st == nil {
					t.Fatalf("recovery: opens=%d err=%v", opens.Load(), err)
				}
				return
			}
			want := ErrNoRoute
			if mode == "deadline" {
				want = context.DeadlineExceeded
			}
			if !errors.Is(err, want) || opens.Load() != 0 {
				t.Fatalf("opens=%d err=%v", opens.Load(), err)
			}
			if mode == "excluded" && s.snapshots.Load() != 0 {
				t.Fatal("consulted excluded peer")
			}
		})
	}
}

func TestRouterPreservesDirectTierAndUsesObservedQuality(t *testing.T) {
	a := readyDirectStats(20 * time.Millisecond)
	a.Paths[0].Loss = .05
	a.Paths[0].RTTVar = 18 * time.Millisecond
	links := map[core.NodeID]*peerLink{}
	weights := map[core.NodeID]int{}
	for id, st := range map[core.NodeID]session.ConnStats{"lossy": a, "steady": readyDirectStats(21 * time.Millisecond), "via": readyRelayedStats(time.Millisecond)} {
		links[id] = linkWithSession(&fakePeerSession{peer: id, role: session.Initiator, stats: st, done: make(chan struct{})})
		weights[id] = 1
	}
	n := newRoutingTestNode(links, weights, 13)
	for range 5 {
		got := n.routeSessions(nil, core.ProtoTCP, core.ClassVIP)
		if len(got) != 3 || got[0].sess.Peer() != "steady" || got[2].sess.Peer() != "via" {
			t.Fatal("relay or lossy route displaced healthy direct route")
		}
	}
	n.tunnels = map[core.NodeID]*tunnelRuntime{"scope": {enabled: true, links: links, memberWeights: weights, memberPriorities: map[core.NodeID]int{"steady": 3, "lossy": 1}, cfg: config.Tunnel{Policy: config.TunnelPolicy{Routing: "standby"}}}}
	got, _ := n.routeSessionsScoped("scope", nil, core.ProtoTCP, core.ClassVIP, "web")
	if len(got) != 3 || got[0].sess.Peer() != "lossy" {
		t.Fatal("VIP overrode explicit failover order")
	}
}

func TestCommittedReplyUsesRemainingBudget(t *testing.T) {
	for _, retry := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		parent, _ := ctx.Deadline()
		var opens int
		links := make(map[core.NodeID]*peerLink)
		for _, id := range []core.NodeID{"a", "b"} {
			links[id] = linkWithSession(&fakePeerSession{
				peer: id, role: session.Initiator, stats: readyDirectStats(time.Millisecond), done: make(chan struct{}),
				openFunc: func(attempt context.Context, _ frame.StreamHeader) (session.Stream, error) {
					opens++
					first, ok := attempt.Deadline()
					if !ok || !first.Before(parent) {
						t.Error("no fallback budget before OPEN")
					}
					return &fakeAwaitStream{awaitFn: func(reply context.Context) error {
						want := parent
						if retry {
							want = first
						}
						if got, ok := reply.Deadline(); !ok || !got.Equal(want) {
							t.Errorf("retry=%v: reply deadline %v, want %v", retry, got, want)
						}
						return nil
					}}, nil
				},
			})
		}
		n := newRoutingTestNode(links, map[core.NodeID]int{"a": 1, "b": 1}, 7)
		st, err := n.openStream(ctx, []core.NodeID{"a", "b"}, frame.StreamHeader{Proto: core.ProtoTCP, TargetPort: 22}, openOptions{allowAmbiguousRetry: retry, maxAmbiguousRetries: 1})
		cancel()
		if err != nil || opens != 1 {
			t.Fatalf("opens=%d err=%v", opens, err)
		}
		_ = st.Close()
	}
}
