package node

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"marmot/internal/controller"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/scheduler"
	"marmot/internal/session"
	"marmot/internal/steering"
)

// ErrNoRoute means no ready, allowed peer has a live session.
var ErrNoRoute = errors.New("node: no live session to any allowed peer")

// OpenStage names the phase at which a stream open attempt failed.
type OpenStage string

// Open stages reported in AttemptOutcome.
const (
	StageSelect     OpenStage = "select"
	StageOpenStream OpenStage = "open_stream"
	StageAwaitReply OpenStage = "await_reply"
)

// AttemptOutcome records the structured result of one candidate attempt.
type AttemptOutcome struct {
	Peer      core.NodeID
	Stage     OpenStage
	Duration  time.Duration
	Err       error
	Retryable bool
	Committed bool // remote forwarder may have already dialed backend / sent PROXY v2
	Ambiguous bool // reply lost or timed out after commitment
}

// OpenError summarises all failed attempts made by openStream.
type OpenError struct {
	Attempts []AttemptOutcome
	LastErr  error
}

func (e *OpenError) Error() string {
	if len(e.Attempts) == 0 {
		if e.LastErr != nil {
			return e.LastErr.Error()
		}
		return ErrNoRoute.Error()
	}
	parts := make([]string, 0, len(e.Attempts))
	for _, a := range e.Attempts {
		tag := string(a.Stage)
		if a.Ambiguous {
			tag += "/ambiguous"
		}
		parts = append(parts, fmt.Sprintf("%s(%s): %v", a.Peer, tag, a.Err))
	}
	return "open failed: " + strings.Join(parts, "; ")
}

func (e *OpenError) Unwrap() error { return e.LastErr }

// Ambiguous reports whether the final attempt ended in an ambiguous post-commit
// state (for example, reply lost after header transmission).
func (e *OpenError) Ambiguous() bool {
	if len(e.Attempts) == 0 {
		return false
	}
	return e.Attempts[len(e.Attempts)-1].Ambiguous
}

type openOptions struct {
	prefix steering.PrefixReader
	// tunnelID scopes routing and accounting to one independent Tunnel when non-empty.
	tunnelID core.NodeID
	// retryOnTargetErr allows trying the next equivalent peer when the remote
	// forwarder returns a definitive pre-commitment target failure
	// (ReplyRefused / ReplyUnreachable). True for port steering, false for
	// conservative arbitrary SOCKS destinations.
	retryOnTargetErr bool
	// allowAmbiguousRetry permits retrying after an ambiguous post-commit
	// failure (reply lost/timeout after header write) up to maxAmbiguousRetries.
	// Off by default to avoid duplicate side effects on non-idempotent targets.
	allowAmbiguousRetry bool
	maxAmbiguousRetries int
}

type routedSession struct {
	sess session.PeerSession
	rtt  time.Duration
}

// Open implements steering.Opener: orders ready, eligible peers via the
// scheduler, opens a stream, waits for the remote forwarder's real target
// reply before returning, and fails over only on definitive pre-commitment
// errors within the caller's deadline budget.
func (n *Node) Open(ctx context.Context, rule steering.Rule, h frame.StreamHeader) (session.Stream, error) {
	return n.OpenWithPrefix(ctx, rule, h, nil)
}

// OpenWithPrefix optionally forwards queued bytes on the selected TCP route.
func (n *Node) OpenWithPrefix(ctx context.Context, rule steering.Rule, h frame.StreamHeader, prefix steering.PrefixReader) (session.Stream, error) {
	allowAmbiguous := false
	if rule.TunnelID != "" {
		n.mu.RLock()
		if tr := n.tunnels[rule.TunnelID]; tr != nil {
			allowAmbiguous = tr.cfg.Policy.AllowAmbiguousRetry
		}
		n.mu.RUnlock()
	}
	return n.openStream(ctx, rule.Peers, h, openOptions{
		prefix:              prefix,
		tunnelID:            rule.TunnelID,
		retryOnTargetErr:    true,
		allowAmbiguousRetry: allowAmbiguous,
		maxAmbiguousRetries: 1,
	})
}

func (n *Node) openStream(ctx context.Context, allowed []core.NodeID, h frame.StreamHeader, opts openOptions) (session.Stream, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !n.admit() {
		return nil, ErrNoRoute
	}
	defer n.admission.RUnlock()
	svcKeyName := fmt.Sprintf("port:%d:%d", h.Proto, h.TargetPort)
	if h.TargetPort == 0 {
		svcKeyName = fmt.Sprintf("exit:%d", h.Proto)
	}
	// Only wait for an existing, allowed session probing a suspect path.
	// No OPEN has been sent yet. Recheck all policies on each fresh snapshot.
	candidates, probing := n.routeSessionsScoped(opts.tunnelID, allowed, h.Proto, h.Class, svcKeyName)
	// Do not renew the budget on each snapshot. A healthy alternative
	// skips the wait entirely, even if other sessions are probing.
	until := time.Now().Add(probing)
	for delay := 5 * time.Millisecond; probing > 0; delay = min(160*time.Millisecond, delay*2) {
		left := time.Until(until)
		if left <= 0 {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(min(delay, left)):
		}
		candidates, probing = n.routeSessionsScoped(opts.tunnelID, allowed, h.Proto, h.Class, svcKeyName)
	}
	if len(candidates) == 0 {
		return nil, ErrNoRoute
	}

	var attempts []AttemptOutcome
	ambiguousRetries := 0
	for i, cand := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, &OpenError{Attempts: attempts, LastErr: err}
		}
		s := cand.sess
		peer := s.Peer()
		start := time.Now()

		if n.tunnelOverQuota(opts.tunnelID, peer) {
			qErr := ErrPeerQuotaExceeded
			if opts.tunnelID != "" {
				qErr = ErrTunnelQuotaExceeded
			}
			attempts = append(attempts, AttemptOutcome{
				Peer: peer, Stage: StageSelect, Duration: time.Since(start),
				Err: qErr, Retryable: true,
			})
			continue
		}

		svcKey := scheduler.ServiceKey{TunnelID: opts.tunnelID, PeerID: peer, Service: svcKeyName}
		var abandon func()
		if n.svcHealth != nil {
			var allowedNow bool
			allowedNow, abandon = n.svcHealth.Reserve(svcKey)
			if !allowedNow {
				continue
			}
		}
		attemptCtx, cancel := subDeadline(ctx, cand.rtt, len(candidates)-i)
		st, err := s.OpenStream(attemptCtx, h)
		if err != nil {
			cancel()
			parentCanceled := ctx.Err() != nil
			// A transport failure before OPEN has no verdict from the target.
			// Another live session of this peer may still reach it.
			if abandon != nil {
				abandon()
			}
			retryable := !parentCanceled
			out := AttemptOutcome{
				Peer: peer, Stage: StageOpenStream, Duration: time.Since(start),
				Err: err, Retryable: retryable,
			}
			attempts = append(attempts, out)
			if !retryable {
				return nil, &OpenError{Attempts: attempts, LastErr: ctx.Err()}
			}
			continue
		}

		var scoped session.Stream
		silent := false
		if a, ok := st.(awaiter); ok {
			// After OPEN a timeout is ambiguous. Reserving time for an
			// illegal replay would abort a slow but successful target dial.
			// A definitive refusal can still use any remaining caller time.
			replyCtx := ctx
			if opts.allowAmbiguousRetry && ambiguousRetries < opts.maxAmbiguousRetries {
				replyCtx = attemptCtx
			}
			// Only consume user data when no later candidate can need it.
			if opts.prefix != nil && h.Proto == core.ProtoTCP && !opts.allowAmbiguousRetry && i == len(candidates)-1 && s.Version() == 2 {
				scoped = n.wrapScopedStream(st, opts.tunnelID, peer)
				if canPipeline(scoped) {
					var data []byte
					data, err = opts.prefix()
					if err == nil && len(data) > 0 {
						err = session.WritePrefix(replyCtx, scoped, data)
					}
				}
			}
			if err == nil {
				// Nothing of the client's was sent yet, so an exit that went
				// silent under the OPEN costs at most an empty connection
				// there. Waiting out the caller's deadline would cost the
				// client its connection.
				stop := func() bool { return false }
				if opts.retryOnTargetErr && scoped == nil && i < len(candidates)-1 {
					replyCtx, stop = untilStalled(replyCtx, s, cand.rtt)
				}
				err = a.AwaitReply(replyCtx)
				silent = stop() && err != nil && ctx.Err() == nil
			}
		}
		cancel()
		if err == nil {
			if n.svcHealth != nil {
				n.svcHealth.RecordSuccess(svcKey)
			}
			if scoped == nil {
				scoped = n.wrapScopedStream(st, opts.tunnelID, peer)
			}
			return scoped, nil
		}
		if scoped != nil {
			st = scoped
		}
		_ = st.Close()

		// Do not consume a half-open slot for an unobserved outcome.
		var re *session.ReplyError
		hasReply := errors.As(err, &re)
		if abandon != nil && (ctx.Err() != nil || !hasReply || (re.Code != frame.ReplyRefused && re.Code != frame.ReplyUnreachable)) {
			abandon()
		}
		// Classify the AwaitReply failure.
		if errors.Is(ctx.Err(), context.Canceled) {
			attempts = append(attempts, AttemptOutcome{
				Peer: peer, Stage: StageAwaitReply, Duration: time.Since(start),
				Err: ctx.Err(), Retryable: false, Committed: true,
			})
			return nil, &OpenError{Attempts: attempts, LastErr: ctx.Err()}
		}

		if hasReply {
			switch re.Code {
			case frame.ReplyDenied:
				// Policy / authorization refusal must never be retried on another member.
				attempts = append(attempts, AttemptOutcome{
					Peer: peer, Stage: StageAwaitReply, Duration: time.Since(start),
					Err: err, Retryable: false,
				})
				return nil, &OpenError{Attempts: attempts, LastErr: err}
			case frame.ReplyRefused, frame.ReplyUnreachable:
				if n.svcHealth != nil {
					n.svcHealth.RecordFailure(svcKey, false)
				}
				retryable := opts.retryOnTargetErr
				attempts = append(attempts, AttemptOutcome{
					Peer: peer, Stage: StageAwaitReply, Duration: time.Since(start),
					Err: err, Retryable: retryable,
				})
				if !retryable {
					return nil, &OpenError{Attempts: attempts, LastErr: err}
				}
				continue
			default:
				attempts = append(attempts, AttemptOutcome{
					Peer: peer, Stage: StageAwaitReply, Duration: time.Since(start),
					Err: err, Retryable: false,
				})
				return nil, &OpenError{Attempts: attempts, LastErr: err}
			}
		}

		if silent {
			attempts = append(attempts, AttemptOutcome{
				Peer: peer, Stage: StageAwaitReply, Duration: time.Since(start),
				Err: errExitSilent, Retryable: true, Committed: true, Ambiguous: true,
			})
			continue
		}

		// Non-ReplyError after OpenStream succeeded (e.g. reply lost, stream
		// closed before reply, or sub-deadline expired): remote forwarder may
		// have already connected to backend and written PROXY v2 (Section 4.1.1).
		retryable := opts.allowAmbiguousRetry && ambiguousRetries < opts.maxAmbiguousRetries && ctx.Err() == nil
		out := AttemptOutcome{
			Peer: peer, Stage: StageAwaitReply, Duration: time.Since(start),
			Err: err, Retryable: retryable, Committed: true, Ambiguous: true,
		}
		attempts = append(attempts, out)
		if !retryable {
			return nil, &OpenError{Attempts: attempts, LastErr: err}
		}
		ambiguousRetries++
	}

	lastErr := ErrNoRoute
	if len(attempts) > 0 {
		lastErr = attempts[len(attempts)-1].Err
	}
	return nil, &OpenError{Attempts: attempts, LastErr: lastErr}
}

var errExitSilent = errors.New("node: exit went silent before answering")

// untilStalled returns a context that ends when s has stopped hearing from
// its peer, and a function that releases it and reports whether that
// happened. A slow target is not a stall: its node still acknowledges.
func untilStalled(ctx context.Context, s session.PeerSession, rtt time.Duration) (context.Context, func() bool) {
	mp, ok := s.(*session.MPSession)
	if !ok {
		return ctx, func() bool { return false }
	}
	// A busy exit is late by a few hundred milliseconds now and then. Trying
	// another one for that would only add connections to its load.
	const every = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(ctx)
	var stalled atomic.Bool
	seen := 0 // checks in a row without an answer
	var t *time.Timer
	var mu sync.Mutex // t is assigned before its first run may reset it
	mu.Lock()
	t = time.AfterFunc(max(8*every, 4*rtt), func() {
		if ctx.Err() != nil {
			return
		}
		if !mp.Unanswered() {
			seen = 0
		} else if seen++; seen >= 2 {
			stalled.Store(true)
			cancel()
			return
		}
		mu.Lock()
		defer mu.Unlock()
		t.Reset(every)
	})
	mu.Unlock()
	return ctx, func() bool {
		t.Stop()
		cancel()
		return stalled.Load()
	}
}

// subDeadline derives a per-attempt deadline from the caller's remaining
// budget and the session's estimated RTT, reserving time for remaining fallback
// candidates when more than one candidate exists.
func subDeadline(parent context.Context, rtt time.Duration, remainingCandidates int) (context.Context, context.CancelFunc) {
	deadline, hasDeadline := parent.Deadline()
	if !hasDeadline || remainingCandidates <= 1 {
		return context.WithCancel(parent)
	}
	rem := time.Until(deadline)
	if rem <= 0 {
		return context.WithCancel(parent)
	}
	// Reserve at least 30% of remaining budget (capped at 1s) for fallbacks,
	// while giving this attempt at least 3*RTT + 250ms when budget allows.
	reserve := min(rem*3/10, time.Second)
	budget := rem - reserve
	if rtt > 0 {
		rttBudget := 3*rtt + 250*time.Millisecond
		if rttBudget < budget {
			// Still allow fair share when remaining budget is generous.
			fair := rem / time.Duration(remainingCandidates)
			budget = max(rttBudget, fair)
		}
	}
	if budget <= 0 || budget >= rem {
		return context.WithCancel(parent)
	}
	return context.WithTimeout(parent, budget)
}

// routeSessions returns ready sessions for eligible peers in scheduler order.
// Each peer contributes at most one Candidate to the scheduler so multiple
// sessions of one peer never multiply its configured weight. Secondary ready
// sessions of a peer are appended after primary sessions as fallbacks.
func (n *Node) routeSessions(allowed []core.NodeID, proto core.Proto, class core.Class) []routedSession {
	routes, _ := n.routeSessionsScoped("", allowed, proto, class, "")
	return routes
}

func (n *Node) routeSessionsScoped(tunnelID core.NodeID, allowed []core.NodeID, proto core.Proto, class core.Class, svcName string) ([]routedSession, time.Duration) {
	n.mu.RLock()
	if !n.running {
		n.mu.RUnlock()
		return nil, 0
	}
	var (
		linksMap   map[core.NodeID]*peerLink
		minimum    map[core.NodeID]int
		weights    map[core.NodeID]int
		priorities map[core.NodeID]int
		policy     = scheduler.PolicyBalanced
		tr         *tunnelRuntime
	)
	if tunnelID != "" {
		tr = n.tunnels[tunnelID]
		if tr == nil || !tr.enabled {
			n.mu.RUnlock()
			return nil, 0
		}
		linksMap = tr.links
		minimum = tr.memberMinimum
		weights = tr.memberWeights
		priorities = tr.memberPriorities
		switch tr.cfg.Policy.Routing {
		case "standby":
			policy = scheduler.PolicyFailover
		case "low_latency":
			policy = scheduler.PolicyLowLatency
		default:
			policy = scheduler.PolicyBalanced
		}
	} else {
		linksMap = n.links
		weights = n.weights
	}

	peers := allowed
	if len(peers) == 0 {
		peers = make([]core.NodeID, 0, len(weights))
		for id := range weights {
			peers = append(peers, id)
		}
	}
	byPeer := map[core.NodeID][]session.PeerSession{}
	for _, id := range peers {
		if _, ok := weights[id]; !ok {
			continue
		}
		if l := linksMap[id]; l != nil {
			if s := l.session(); s != nil {
				byPeer[id] = append(byPeer[id], s)
			}
		}
	}
	if n.acceptor != nil {
		for _, s := range n.acceptor.Sessions() {
			if s.TunnelID() != tunnelID {
				continue
			}
			if _, ok := weights[s.Peer()]; !ok {
				continue
			}
			if ss, ok := byPeer[s.Peer()]; ok || slices.Contains(peers, s.Peer()) {
				byPeer[s.Peer()] = append(ss, s)
			}
		}
	}
	pick := n.picker
	n.mu.RUnlock()
	n.ctlMu.Lock()
	health := n.ctl.health
	n.ctlMu.Unlock()

	type peerGroup struct {
		sessions []routedSession
	}
	groups := make([]peerGroup, 0, len(byPeer))
	cands := make([]scheduler.Candidate, 0, len(byPeer))
	var probing time.Duration
	now := time.Now()
	for id, ss := range byPeer {
		ranked, bestCand, ok, suspect := rankPeerSessions(ss, proto, minimum[id])
		probing = max(probing, suspect)
		if !ok {
			continue
		}
		h, known := health[controller.Membership{Tunnel: tunnelID, Peer: id}]
		bestCand.Peer = id
		bestCand.Weight = healthWeight(weights[id], h, known)
		if priorities != nil {
			bestCand.Priority = priorities[id]
			bestCand.Demoted = policy == scheduler.PolicyFailover && n.demoted(tunnelID, id, now)
		}
		bestCand.OverCap = n.tunnelOverQuota(tunnelID, id)
		if svcName != "" && n.svcHealth != nil {
			allow, hf, unk := n.svcHealth.Preview(scheduler.ServiceKey{
				TunnelID: tunnelID, PeerID: id, Service: svcName,
			})
			if !allow {
				bestCand.Denied = true
			} else {
				bestCand.HealthFactor = hf
				bestCand.Unknown = unk
			}
		}
		groups = append(groups, peerGroup{sessions: ranked})
		cands = append(cands, bestCand)
	}
	order := pick.OrderWithPolicy(policy, class, cands)
	// Stabilize only within the leading eligible tier. A cheap relay
	// must not displace a direct route or override explicit failover priority.
	if policy != scheduler.PolicyFailover && (policy == scheduler.PolicyLowLatency || class == core.ClassVIP) && len(order) > 0 {
		tier := make([]scheduler.Candidate, 0, len(order))
		for _, idx := range order {
			if cands[idx].Relayed != cands[order[0]].Relayed {
				break
			}
			tier = append(tier, cands[idx])
		}
		primary := n.hysteresisSelect(routeScope{tunnelID, svcName, class}, tier)
		for pos := 1; pos < len(tier); pos++ {
			if tier[pos].Peer == primary {
				idx := order[pos]
				copy(order[1:pos+1], order[:pos])
				order[0] = idx
				break
			}
		}
	}
	out := make([]routedSession, 0, len(order))
	for _, i := range order {
		out = append(out, groups[i].sessions[0])
	}
	// Secondary ready sessions of the same peers as fallbacks, without
	// multiplying any peer's weight in the primary scheduler draw.
	for _, i := range order {
		if len(groups[i].sessions) > 1 {
			out = append(out, groups[i].sessions[1:]...)
		}
	}
	if len(cands) != 0 {
		return out, 0
	}
	return out, probing
}

type routeScope struct {
	tunnel  core.NodeID
	service string
	class   core.Class
}

func (n *Node) hysteresisSelect(scope routeScope, cands []scheduler.Candidate) core.NodeID {
	n.hystMu.Lock()
	if n.hysteresis == nil {
		n.hysteresis = map[routeScope]*scheduler.HysteresisSelector{}
	}
	sel := n.hysteresis[scope]
	if sel == nil {
		sel = scheduler.NewHysteresisSelector()
		n.hysteresis[scope] = sel
	}
	n.hystMu.Unlock()
	return sel.Select(cands)
}

func probeRecoveryBudget(p session.PathInfo) time.Duration {
	const normal = 155 * time.Millisecond
	if p.Meta.Transport != "managed-tcp" {
		return normal
	}
	// Include one measured round trip through the outer carrier and
	// its jitter. A cold managed link may still be awaiting its first ACK.
	return min(2*time.Second, max(500*time.Millisecond, p.RTT+4*p.RTTVar))
}

// rankPeerSessions filters to live, ready, proto-capable sessions for a peer
// and orders them: direct ready before relayed ready, outbound before inbound,
// lower RTT, then newest Started(). Unready sessions are excluded from new
// stream selection (they keep their resume_timeout window for existing streams).
func rankPeerSessions(ss []session.PeerSession, proto core.Proto, minimum int) ([]routedSession, scheduler.Candidate, bool, time.Duration) {
	type scored struct {
		sess    session.PeerSession
		cand    scheduler.Candidate
		relayed bool
		rtt     time.Duration
		out     bool
		started time.Time
	}
	var probing time.Duration
	var ready []scored
	for _, s := range ss {
		if !live(s) || (proto == core.ProtoUDP && s.Caps()&crypto.CapUDP == 0) {
			continue
		}
		var st session.ConnStats
		streams := -1
		if snap, ok := s.(interface {
			RoutingStats() (session.ConnStats, int)
		}); ok {
			st, streams = snap.RoutingStats()
		} else {
			st = s.Stats()
		}
		p, ok := activePath(st)
		if !ok || !meetsMinimum(st, minimum) {
			for i := range st.Paths {
				if st.Paths[i].Suspect && !st.Paths[i].Draining {
					probing = max(probing, probeRecoveryBudget(st.Paths[i]))
				}
			}
			continue
		}
		if streams < 0 {
			streams = s.NumStreams()
		}
		rel := isRelayed(p.Meta)
		ready = append(ready, scored{
			sess: s,
			cand: scheduler.Candidate{
				AwaitingProgress: st.AwaitingProgress,
				RTT:              p.RTT,
				Jitter:           p.RTTVar, Loss: p.Loss,
				Relayed: rel,
				Streams: streams,
			},
			relayed: rel,
			rtt:     p.RTT,
			out:     s.Role() == session.Initiator,
			started: s.Started(),
		})
	}
	if len(ready) == 0 {
		return nil, scheduler.Candidate{}, false, probing
	}
	slices.SortStableFunc(ready, func(a, b scored) int {
		// Prefer a session still acknowledging data before applying the
		// usual direction and RTT tie-breakers. Never replay a committed OPEN.
		if a.cand.AwaitingProgress != b.cand.AwaitingProgress {
			if a.cand.AwaitingProgress {
				return 1
			}
			return -1
		}
		if a.relayed != b.relayed {
			if !a.relayed {
				return -1
			}
			return 1
		}
		if a.out != b.out {
			if a.out {
				return -1
			}
			return 1
		}
		if (a.rtt == 0) != (b.rtt == 0) {
			if a.rtt == 0 {
				return 1
			}
			return -1
		}
		if c := cmp.Compare(a.rtt, b.rtt); c != 0 {
			return c
		}
		if a.started.After(b.started) {
			return -1
		}
		if b.started.After(a.started) {
			return 1
		}
		return 0
	})
	ranked := make([]routedSession, len(ready))
	for i := range ready {
		ranked[i] = routedSession{sess: ready[i].sess, rtt: ready[i].rtt}
	}
	return ranked, ready[0].cand, true, 0
}

// Unlimited accounts still count traffic. Write through every wrapper,
// but defer bounded or paced streams to the normal forwarding path.
func canPipeline(st session.Stream) bool {
	for {
		layer, ok := st.(*shapedStream)
		if !ok {
			return true
		}
		if _, limited := layer.quota.Remaining(); limited || layer.limiter != nil {
			return false
		}
		st = layer.Stream
	}
}
