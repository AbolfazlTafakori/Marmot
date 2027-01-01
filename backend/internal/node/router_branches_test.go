package node

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/session"
)

// openPeer is a ready session whose OPEN and reply outcomes are fixed.
type openPeer struct {
	*fakePeerSession
	opens atomic.Int64
}

func newOpenPeer(id core.NodeID, rtt time.Duration, openErr, replyErr error) *openPeer {
	p := &openPeer{fakePeerSession: &fakePeerSession{
		peer: id, role: session.Initiator, stats: readyDirectStats(rtt), done: make(chan struct{}),
	}}
	p.openFunc = func(context.Context, frame.StreamHeader) (session.Stream, error) {
		p.opens.Add(1)
		if openErr != nil {
			return nil, openErr
		}
		return &fakeAwaitStream{awaitFn: func(context.Context) error { return replyErr }}, nil
	}
	return p
}

// pairNode routes to "a" before "b": standby priorities of a tunnel fix the
// order, so each case knows which peer is tried first.
func pairNode(a, b session.PeerSession) *Node {
	n := newRoutingTestNode(map[core.NodeID]*peerLink{}, map[core.NodeID]int{}, 1)
	n.tunnels = map[core.NodeID]*tunnelRuntime{"t": {
		enabled:          true,
		cfg:              config.Tunnel{Policy: config.TunnelPolicy{Routing: "standby"}},
		links:            map[core.NodeID]*peerLink{"a": linkWithSession(a), "b": linkWithSession(b)},
		memberWeights:    map[core.NodeID]int{"a": 1, "b": 1},
		memberPriorities: map[core.NodeID]int{"a": 1, "b": 2},
	}}
	return n
}

var branchHeader = frame.StreamHeader{Proto: core.ProtoTCP, Class: core.ClassTunneled, TargetPort: 80}

func openVia(ctx context.Context, n *Node, opts openOptions) (session.Stream, error) {
	opts.tunnelID = "t"
	return n.openStream(ctx, []core.NodeID{"a", "b"}, branchHeader, opts)
}

func TestOpenStreamOutcomes(t *testing.T) {
	broken := errors.New("carrier broke")
	refused := &session.ReplyError{Code: frame.ReplyRefused}
	for _, tc := range []struct {
		name           string
		openA, replyA  error
		openB, replyB  error
		opts           openOptions
		ok             bool
		wantB          int64
		stage          OpenStage
		ambiguous      bool
		message, cause string
	}{
		{name: "open failure tries the next", openA: broken, ok: true, wantB: 1},
		{name: "both opens fail", openA: broken, openB: broken, wantB: 1, stage: StageOpenStream, message: "a(open_stream): carrier broke"},
		{name: "refusal tries the next", replyA: refused, opts: openOptions{retryOnTargetErr: true}, ok: true, wantB: 1},
		{name: "refusal is final for arbitrary targets", replyA: refused, stage: StageAwaitReply},
		{name: "unknown code is final", replyA: &session.ReplyError{Code: 0x7f}, opts: openOptions{retryOnTargetErr: true}, stage: StageAwaitReply},
		{name: "lost reply is final", replyA: io.ErrUnexpectedEOF, stage: StageAwaitReply, ambiguous: true, message: "a(await_reply/ambiguous)"},
		{name: "lost reply retried when allowed", replyA: io.ErrUnexpectedEOF, opts: openOptions{allowAmbiguousRetry: true, maxAmbiguousRetries: 1}, ok: true, wantB: 1},
		{name: "only one ambiguous retry", replyA: io.ErrUnexpectedEOF, replyB: io.ErrUnexpectedEOF, opts: openOptions{allowAmbiguousRetry: true, maxAmbiguousRetries: 1}, wantB: 1, stage: StageAwaitReply, ambiguous: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newOpenPeer("a", time.Millisecond, tc.openA, tc.replyA)
			b := newOpenPeer("b", time.Millisecond, tc.openB, tc.replyB)
			st, err := openVia(context.Background(), pairNode(a, b), tc.opts)
			if (err == nil) != tc.ok || a.opens.Load() != 1 || b.opens.Load() != tc.wantB {
				t.Fatal(err, a.opens.Load(), b.opens.Load())
			}
			if tc.ok {
				_ = st.Close()
				return
			}
			var oe *OpenError
			if !errors.As(err, &oe) || oe.Attempts[len(oe.Attempts)-1].Stage != tc.stage || oe.Ambiguous() != tc.ambiguous {
				t.Fatal(err)
			}
			if !strings.Contains(err.Error(), tc.message) {
				t.Fatal(err)
			}
		})
	}
}

func TestOpenStreamStopsWithItsCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a, b := newOpenPeer("a", time.Millisecond, nil, nil), newOpenPeer("b", time.Millisecond, nil, nil)
	n := pairNode(a, b)
	if _, err := openVia(ctx, n, openOptions{}); !errors.Is(err, context.Canceled) || a.opens.Load() != 0 {
		t.Fatal(err)
	}
	for _, during := range []string{"open", "reply"} {
		ctx, cancel := context.WithCancel(context.Background())
		a := newOpenPeer("a", time.Millisecond, nil, nil)
		a.openFunc = func(context.Context, frame.StreamHeader) (session.Stream, error) {
			if during == "open" {
				cancel()
				return nil, ctx.Err()
			}
			return &fakeAwaitStream{awaitFn: func(context.Context) error { cancel(); return ctx.Err() }}, nil
		}
		_, err := openVia(ctx, pairNode(a, b), openOptions{retryOnTargetErr: true, allowAmbiguousRetry: true, maxAmbiguousRetries: 1})
		if !errors.Is(err, context.Canceled) || b.opens.Load() != 0 {
			t.Fatal(during, err, b.opens.Load())
		}
		cancel()
	}
}

func TestOpenStreamAdmissionAndQuota(t *testing.T) {
	a, b := newOpenPeer("a", time.Millisecond, nil, nil), newOpenPeer("b", time.Millisecond, nil, nil)
	n := pairNode(a, b)
	n.reserved = true
	if _, err := openVia(context.Background(), n, openOptions{}); !errors.Is(err, ErrNoRoute) {
		t.Fatal(err)
	}
	n.reserved = false
	if _, err := n.openStream(context.Background(), nil, branchHeader, openOptions{tunnelID: "gone"}); !errors.Is(err, ErrNoRoute) {
		t.Fatal(err)
	}

	spent := core.NewQuotaCounter(1)
	spent.Charge(1)
	n.tunnels["t"].memberQuotas = map[core.NodeID]*core.QuotaCounter{"a": spent}
	st, err := openVia(context.Background(), n, openOptions{})
	if err != nil || a.opens.Load() != 0 || b.opens.Load() != 1 {
		t.Fatal(err, a.opens.Load(), b.opens.Load())
	}
	_ = st.Close()
	// A spent peer is not even a candidate.
	n.tunnels["t"].memberQuotas["b"] = spent
	if _, err = openVia(context.Background(), n, openOptions{}); !errors.Is(err, ErrNoRoute) || b.opens.Load() != 1 {
		t.Fatal(err, b.opens.Load())
	}

	// A quota spent after the candidates were chosen is still enforced.
	n.tunnels["t"].memberQuotas = map[core.NodeID]*core.QuotaCounter{}
	a.openFunc = func(context.Context, frame.StreamHeader) (session.Stream, error) {
		n.tunnels["t"].memberQuotas["b"] = spent
		return nil, io.ErrClosedPipe
	}
	_, err = openVia(context.Background(), n, openOptions{})
	var oe *OpenError
	if !errors.As(err, &oe) || !errors.Is(err, ErrTunnelQuotaExceeded) || oe.Attempts[1].Stage != StageSelect || b.opens.Load() != 1 {
		t.Fatal(err, b.opens.Load())
	}
}

func TestOpenErrorWithoutAttempts(t *testing.T) {
	empty := &OpenError{}
	if empty.Error() != ErrNoRoute.Error() || empty.Ambiguous() {
		t.Fatal(empty)
	}
	if e := (&OpenError{LastErr: io.EOF}); e.Error() != io.EOF.Error() || !errors.Is(e, io.EOF) {
		t.Fatal(e)
	}
}

// probingPeer's only path turns from suspect to healthy after a few looks.
type probingPeer struct {
	*openPeer
	looks, healthyAfter int
}

func (p *probingPeer) Stats() session.ConnStats {
	p.looks++
	if p.looks > p.healthyAfter {
		return readyDirectStats(time.Millisecond)
	}
	return session.ConnStats{Paths: []session.PathInfo{{ID: 1, Suspect: true}}}
}

func TestOpenStreamWaitsForAProbingPath(t *testing.T) {
	none := newOpenPeer("b", time.Millisecond, nil, nil)
	close(none.done)
	recovers := &probingPeer{openPeer: newOpenPeer("a", time.Millisecond, nil, nil), healthyAfter: 2}
	st, err := openVia(context.Background(), pairNode(recovers, none), openOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	stays := &probingPeer{openPeer: newOpenPeer("a", time.Millisecond, nil, nil), healthyAfter: 1 << 20}
	start := time.Now()
	if _, err := openVia(context.Background(), pairNode(stays, none), openOptions{}); !errors.Is(err, ErrNoRoute) {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 100*time.Millisecond || d > 2*time.Second {
		t.Fatal("probe budget", d)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := openVia(ctx, pairNode(stays, none), openOptions{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

// TestRankPeerSessions checks each tie-breaker against the one below it.
func TestRankPeerSessions(t *testing.T) {
	now := time.Now()
	mk := func(edit func(*fakePeerSession)) *fakePeerSession {
		f := &fakePeerSession{role: session.Initiator, stats: readyDirectStats(10 * time.Millisecond), started: now, done: make(chan struct{})}
		edit(f)
		return f
	}
	plain := func(*fakePeerSession) {}
	for name, worse := range map[string]func(*fakePeerSession){
		"stalled": func(f *fakePeerSession) { f.stats.AwaitingProgress = true },
		"relayed": func(f *fakePeerSession) { f.stats = readyRelayedStats(time.Millisecond) },
		"inbound": func(f *fakePeerSession) { f.role = session.Responder; f.stats = readyDirectStats(time.Millisecond) },
		"no rtt":  func(f *fakePeerSession) { f.stats = readyDirectStats(0) },
		"slower":  func(f *fakePeerSession) { f.stats = readyDirectStats(time.Second) },
		"older":   func(f *fakePeerSession) { f.started = now.Add(-time.Hour) },
	} {
		good, bad := mk(plain), mk(worse)
		for _, in := range [][]session.PeerSession{{good, bad}, {bad, good}} {
			ranked, _, ok, _ := rankPeerSessions(in, core.ProtoTCP, 0)
			if !ok || len(ranked) != 2 || ranked[0].sess != good {
				t.Fatal(name, "ranked first")
			}
		}
	}
	same := []session.PeerSession{mk(plain), mk(plain)}
	if ranked, _, _, _ := rankPeerSessions(same, core.ProtoTCP, 0); ranked[0].sess != same[0] {
		t.Fatal("equal sessions reordered")
	}
	tcpOnly := mk(plain)
	udp := mk(func(f *fakePeerSession) { f.caps = crypto.CapUDP })
	ranked, _, ok, _ := rankPeerSessions([]session.PeerSession{tcpOnly, udp}, core.ProtoUDP, 0)
	if !ok || len(ranked) != 1 || ranked[0].sess != udp {
		t.Fatal("UDP capability")
	}
	dead := mk(plain)
	close(dead.done)
	if _, _, ok, probing := rankPeerSessions([]session.PeerSession{dead}, core.ProtoTCP, 0); ok || probing != 0 {
		t.Fatal("dead session ranked")
	}
}

func TestRouteSessionsScopedPolicies(t *testing.T) {
	a, b := newOpenPeer("a", time.Millisecond, nil, nil), newOpenPeer("b", 200*time.Millisecond, nil, nil)
	n := pairNode(a, b)
	tr := n.tunnels["t"]
	for _, routing := range []string{"low_latency", "balanced"} {
		tr.cfg.Policy.Routing = routing
		got, probing := n.routeSessionsScoped("t", nil, core.ProtoTCP, core.ClassVIP, "")
		if len(got) != 2 || probing != 0 {
			t.Fatal(routing, len(got), probing)
		}
		if routing == "low_latency" && got[0].sess != a {
			t.Fatal("low latency chose the slow peer")
		}
	}
	if got, _ := n.routeSessionsScoped("t", []core.NodeID{"stranger", "b"}, core.ProtoTCP, core.ClassTunneled, ""); len(got) != 1 || got[0].sess != b {
		t.Fatal("unknown peer admitted")
	}
	tr.enabled = false
	if got, _ := n.routeSessionsScoped("t", nil, core.ProtoTCP, core.ClassTunneled, ""); got != nil {
		t.Fatal("disabled tunnel routed")
	}
	n.running = false
	if got, _ := n.routeSessionsScoped("", nil, core.ProtoTCP, core.ClassTunneled, ""); got != nil {
		t.Fatal("stopped node routed")
	}
}
