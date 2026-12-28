// Package node wires the data plane together and is the only object the
// control plane talks to: Start, Stop, Reload, Snapshot, Subscribe.
package node

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/forwarder"
	"marmot/internal/frame"
	"marmot/internal/scheduler"
	"marmot/internal/session"
	"marmot/internal/socks5"
	"marmot/internal/steering"
	"marmot/internal/transport"
)

// Errors returned by Node.
var (
	ErrNotRunning      = errors.New("node: not running")
	ErrAlreadyRunning  = errors.New("node: already running")
	ErrRestartRequired = errors.New("node: node id or identity changed; restart required")
	// ErrRotationUnsupported: rotating /64 addresses need Linux (ADR-0018).
	ErrRotationUnsupported = errors.New("node: local.ipv6_rotation needs Linux (IPV6_FREEBIND)")
)

// Options are fixed for the life of a Node.
type Options struct {
	Aggregate        func(*Status)
	ExternalSteering bool // A fleet supervisor owns the user-facing sockets.
	QuotaStore       QuotaStore
	Version          string
	Logger           *slog.Logger

	// exitDestinations overrides the exit destination rule; only this
	// package's tests set it, since every address on a test host is local.
	exitDestinations func(netip.Addr) bool
	// refusalProbe replaces the dial that confirms a failed primary; only
	// this package's tests set it, since a refusal is reported differently
	// by each host.
	refusalProbe refusalProbe
}

// Node is one running Marmot instance.
type Node struct {
	sharedHandler SharedHandler
	trials        trialManager
	credit        quotaRegistry
	identity      *crypto.Identity
	version       string
	// exitDestinations: see Options; nil means the ADR-0010 rule.
	exitDestinations func(netip.Addr) bool
	refusalProbe     refusalProbe // see Options; nil means dialRefusal
	log              *slog.Logger
	events           *eventBus

	aggregate        func(*Status)
	externalSteering bool
	reserved         bool
	admission        sync.RWMutex // Held across incoming flows and outbound OPEN, exclusive for idle maintenance.
	lifecycle        sync.Mutex   // serialises Start, Reload and Stop
	stopping         atomic.Bool  // stopLocked waits for goroutines that may want lifecycle

	mu              sync.RWMutex // guards the fields below
	cfg             *config.Config
	running         bool
	started         time.Time
	links           map[core.NodeID]*peerLink
	tunnels         map[core.NodeID]*tunnelRuntime
	weights         map[core.NodeID]int
	policies        map[core.NodeID]*peerPolicy
	listeners       map[string]*interListener
	acceptor        *session.Acceptor
	forwarder       *forwarder.Forwarder
	steering        *steering.Steering
	socks           *socks5.Server  // exit-mode inbound; nil when disabled
	splitDNS        *splitDNSServer // anti-leak split-DNS UDP listener; nil when disabled
	split           splitRouting    // active exit split-routing rules
	picker          *scheduler.Picker
	svcHealth       *scheduler.ServiceHealthTracker
	hystMu          sync.Mutex
	hysteresis      map[routeScope]*scheduler.HysteresisSelector
	reconnectBudget *dialBudget
	guardMu         sync.Mutex // guards guards
	guards          map[memberKey]*exitGuard

	ctx    context.Context // cancelled by Stop; parent of stream serving
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// Bytes of sessions that have ended, per peer, so peer totals keep
	// growing across reconnects. Guarded by totalsMu.
	totalsMu sync.Mutex
	closed   map[core.NodeID]byteTotals

	speedTests   atomic.Int32  // speed tests served now
	transit      atomic.Int64  // relayed paths passing through this node now
	transitBytes atomic.Uint64 // bytes of ended relayed paths

	dials dialLog      // dial results for the controller
	ctlMu sync.Mutex   // guards ctl
	ctl   controlState // the controller's latest view, for status and routing
}

// byteTotals are bytes sent to and received from a peer.
type byteTotals struct{ sent, recv uint64 }

// New creates a stopped node. cfg must be validated.
func New(cfg *config.Config, identity *crypto.Identity, opts Options) (*Node, error) {
	if cfg == nil || identity == nil {
		return nil, errors.New("node: config and identity required")
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Node{aggregate: opts.Aggregate, externalSteering: opts.ExternalSteering, credit: quotaRegistry{store: opts.QuotaStore}, identity: identity, version: opts.Version, log: log, events: newEventBus(), cfg: cfg,
		exitDestinations: opts.exitDestinations, refusalProbe: opts.refusalProbe, picker: scheduler.New(),
		svcHealth:       scheduler.NewServiceHealthTracker(scheduler.ServiceHealthConfig{}),
		hysteresis:      map[routeScope]*scheduler.HysteresisSelector{},
		guards:          map[memberKey]*exitGuard{},
		reconnectBudget: &dialBudget{limit: DialCapacity()},
		closed:          map[core.NodeID]byteTotals{}}, nil
}

// PublicKey returns this node's identity key.
func (n *Node) PublicKey() ed25519.PublicKey { return n.identity.PublicKey() }

// Sign signs msg with this node's identity key (used for join tokens).
func (n *Node) Sign(msg []byte) []byte { return n.identity.Sign(msg) }

// Config returns the configuration in effect. Callers must not modify it.
func (n *Node) Config() *config.Config {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.cfg
}

// Subscribe returns a channel of live events and a function to stop.
func (n *Node) Subscribe() (<-chan Event, func()) { return n.events.subscribe() }

// Start binds every listener and starts dialing peers. If anything cannot
// be bound, it stops what it started and returns the reason.
func (n *Node) Start() error {
	n.lifecycle.Lock()
	defer n.lifecycle.Unlock()
	n.mu.Lock()
	if n.running {
		n.mu.Unlock()
		return ErrAlreadyRunning
	}
	cfg := n.cfg
	n.mu.Unlock()

	if cfg.Local.IPv6Rotation.Enabled && !transport.FreebindSupported {
		return ErrRotationUnsupported
	}
	if err := n.loadCredit(); err != nil {
		return err
	}
	keys, err := peerKeys(cfg)
	if err != nil {
		return err
	}
	fwd, err := forwarder.New(n.forwarderPolicy(cfg), n.log.With("component", "forwarder"))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	acc, err := session.NewAcceptor(session.AcceptorConfig{
		Local: n.identity, Peers: keys, Caps: n.localCaps(cfg),
		Conn:      connConfig(cfg, n.log.With("component", "session")),
		OnSession: n.onInbound,
		Authorize: buildTunnelAuthorizer(cfg),
		Logger:    n.log.With("component", "acceptor"),
	})
	if err != nil {
		cancel()
		return err
	}
	st, err := steering.New(steering.Config{Opener: n, MaxPerClient: cfg.Steering.MaxConnsPerIP, UDPIdleTimeout: cfg.Session.UDPIdleTimeout.D(),
		Logger: n.log.With("component", "steering")})
	if err != nil {
		cancel()
		return err
	}

	n.mu.Lock()
	n.ctx, n.cancel = ctx, cancel
	n.forwarder, n.acceptor, n.steering = fwd, acc, st
	n.links, n.listeners = map[core.NodeID]*peerLink{}, map[string]*interListener{}
	n.tunnels = map[core.NodeID]*tunnelRuntime{}
	n.weights = peerWeights(cfg)
	n.policies = buildPeerPolicies(nil, cfg)
	n.bindPeers()
	n.split = parseSplitRouting(cfg.SOCKS5)
	n.running, n.started = true, time.Now()
	n.mu.Unlock()

	errs := []error{n.applyListeners(cfg)}
	n.applyLinks(nil, cfg)
	if err := n.applyTunnels(nil, cfg); err != nil {
		errs = append(errs, err)
	}
	n.wg.Add(2)
	go n.controlLoop(ctx)
	go n.guardLoop(ctx)
	n.mu.RLock()
	rules := n.activeSteeringRulesLocked(cfg)
	n.mu.RUnlock()
	if err := st.Update(rules); err != nil {
		errs = append(errs, err)
	}
	if err := n.applySOCKS5(nil, cfg); err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		n.stopLocked()
		return fmt.Errorf("node start: %w", err)
	}
	n.log.Info("node started", "node", cfg.Node.ID, "role", cfg.Node.Role, "peers", len(cfg.Peers))
	return nil
}

// Stop closes every listener, session and user connection and waits for
// all goroutines.
func (n *Node) Stop() error {
	n.lifecycle.Lock()
	defer n.lifecycle.Unlock()
	n.mu.RLock()
	running := n.running
	n.mu.RUnlock()
	if !running {
		return ErrNotRunning
	}
	n.stopLocked()
	n.log.Info("node stopped")
	return n.settleCredit()
}

// stopLocked tears everything down; the caller holds lifecycle.
func (n *Node) stopLocked() {
	n.stopping.Store(true)
	defer n.stopping.Store(false)
	n.mu.Lock()
	n.running = false
	links, tunnels, listeners := n.links, n.tunnels, n.listeners
	n.links, n.tunnels, n.listeners = nil, nil, nil
	n.mu.Unlock()

	_ = n.steering.Close()
	for _, tr := range tunnels {
		tr.stopServicesAndLinks()
	}
	n.mu.Lock()
	socks, splitDNS := n.socks, n.splitDNS
	n.socks, n.splitDNS = nil, nil
	n.mu.Unlock()
	if socks != nil {
		_ = socks.Close()
	}
	if splitDNS != nil {
		_ = splitDNS.Close()
	}
	for _, l := range listeners {
		l.close()
	}
	for _, l := range links {
		l.stop()
	}
	_ = n.acceptor.Close()
	n.cancel()
	n.wg.Wait()
}

// onInbound starts serving a session a peer dialed to us.
// applyInboundLanesLocked runs before accepting streams and when publishing
// a new tunnel snapshot. Serializing both with n.mu prevents a late Hello
// from restoring a superseded target. Legacy sessions keep their own policy.
func (n *Node) applyInboundLanesLocked(s session.PeerSession) {
	mp, ok := s.(*session.MPSession)
	if !ok || s.TunnelID() == "" {
		return
	}
	tr := n.tunnels[s.TunnelID()]
	if tr == nil || !tr.enabled || !tr.allowedMembers[s.Peer()] {
		return
	}
	mp.SetActiveLanes(tr.cfg.PolicyFor(string(s.Peer())).TargetActiveLanes)
}

func (n *Node) onInbound(s session.PeerSession) {
	n.mu.RLock()
	n.applyInboundLanesLocked(s)
	n.mu.RUnlock()
	n.events.publish(EventPeerState, map[string]any{"peer": s.Peer(), "state": "up", "direction": "inbound"})
	n.serveSession(s)
}

// serveSession accepts the peer's streams on s and delivers them locally
// until s ends.
func (n *Node) serveSession(s session.PeerSession) {
	n.mu.RLock()
	ctx, fwd := n.ctx, n.forwarder
	for _, l := range n.links {
		l.kick() // a new session may be the relay another peer waits for
	}
	n.mu.RUnlock()
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		defer n.foldSession(s)
		for {
			st, h, err := session.AcceptNextStream(ctx, s)
			if err != nil {
				return
			}
			if !n.admit() {
				_, _ = st.Write([]byte{frame.ReplyUnreachable})
				_ = st.Close()
				continue
			}
			n.wg.Add(1)
			go func() {
				defer n.wg.Done()
				defer n.admission.RUnlock()
				if h.Path {
					n.servePath(ctx, s, st, h)
					return
				}
				if h.Dest.Host == sharedHost {
					n.serveShared(s, st)
					return
				}
				if isTrial(h) {
					n.serveTrial(ctx, s, st)
					return
				}
				if isSpeedTest(h) {
					n.serveSpeedTest(ctx, n.wrapScopedStream(st, s.TunnelID(), s.Peer()))
					return
				}
				if n.tunnelOverQuota(s.TunnelID(), s.Peer()) {
					_, _ = st.Write([]byte{frame.ReplyDenied})
					_ = st.Close()
					return
				}
				fwd.ServeScoped(ctx, n.wrapScopedStream(st, s.TunnelID(), s.Peer()), h, s.TunnelID())
			}()
		}
	}()
}

// foldSession adds an ended session's bytes to its peer's totals. The
// stream accept loop ends exactly when the session does, so each session
// is folded once.
func (n *Node) foldSession(s session.PeerSession) {
	<-s.Done()
	st := s.Stats()
	n.totalsMu.Lock()
	t := n.closed[s.Peer()]
	t.sent += st.SentOff + st.DatagramBytesSent
	t.recv += st.RecvOff + st.DatagramBytesRecv
	n.closed[s.Peer()] = t
	n.totalsMu.Unlock()
}

// EventCounts returns how many events of each type have occurred, for
// metrics such as the failover count.
func (n *Node) EventCounts() map[string]uint64 { return n.events.snapshotCounts() }

func peerWeights(c *config.Config) map[core.NodeID]int {
	m := make(map[core.NodeID]int, len(c.Peers))
	for i := range c.Peers {
		m[core.NodeID(c.Peers[i].ID)] = c.Peers[i].Weight
	}
	return m
}
