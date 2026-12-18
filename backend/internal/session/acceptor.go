package session

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"

	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/transport"
)

// AcceptorConfig configures the inbound side.
type AcceptorConfig struct {
	Local *crypto.Identity
	Peers *PeerKeys
	Caps  uint32
	Conn  ConnConfig // Role is set to Responder
	// OnSession receives every new inbound session. It must not block.
	OnSession func(PeerSession)
	// Authorize optionally verifies whether peer is permitted to open a session
	// for tunnelID (empty tunnelID = legacy unscoped session).
	Authorize func(peer, tunnelID core.NodeID) bool
	Logger    *slog.Logger
}

type pendingSession struct {
	peerKey  ed25519.PublicKey
	tunnelID core.NodeID
	caps     uint32
	ready    chan struct{}
	sess     acceptedSession
}

// Acceptor authenticates inbound paths and sorts them into sessions: a
// Hello without JOIN starts a session (v2 when both sides offer
// CapMultipath, else v1), a JOIN adds a path to one.
type Acceptor struct {
	cfg       AcceptorConfig
	log       *slog.Logger
	peers     atomic.Pointer[PeerKeys]
	authorize atomic.Pointer[func(peer, tunnelID core.NodeID) bool]
	responder *crypto.Responder

	mu       sync.Mutex
	sessions map[crypto.SessionID]acceptedSession
	pending  map[crypto.SessionID]*pendingSession
	closed   bool
	wg       sync.WaitGroup
}

// NewAcceptor creates an acceptor.
func NewAcceptor(cfg AcceptorConfig) (*Acceptor, error) {
	if cfg.Local == nil || cfg.Peers == nil || cfg.OnSession == nil {
		return nil, errors.New("session: acceptor needs identity, peers and OnSession")
	}
	cfg.Conn.Role = Responder
	if err := cfg.Conn.validate(); err != nil {
		return nil, err
	}
	log := cfg.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	a := &Acceptor{
		cfg:      cfg,
		log:      log,
		sessions: make(map[crypto.SessionID]acceptedSession),
		pending:  make(map[crypto.SessionID]*pendingSession),
	}
	a.peers.Store(cfg.Peers)
	if cfg.Authorize != nil {
		fn := cfg.Authorize
		a.authorize.Store(&fn)
	}
	a.responder = crypto.NewResponder(cfg.Local, func(x []byte) (ed25519.PublicKey, bool) {
		return a.peers.Load().lookupX25519(x)
	})
	return a, nil
}

// SetPeers replaces the peer directory. Sessions of peers that are gone,
// or whose key changed, are closed at once (revocation).
func (a *Acceptor) SetPeers(k *PeerKeys) {
	a.peers.Store(k)
	a.mu.Lock()
	var revoked []acceptedSession
	for _, s := range a.sessions {
		if pub, ok := k.KeyOf(s.Peer()); !ok || !pub.Equal(s.PeerKey()) {
			revoked = append(revoked, s)
		}
	}
	a.mu.Unlock()
	for _, s := range revoked {
		a.log.Info("peer revoked; closing session", "peer", s.Peer())
		s.revoke()
	}
}

// SetAuthorize replaces the tunnel authorization callback for new inbound sessions.
func (a *Acceptor) SetAuthorize(fn func(peer, tunnelID core.NodeID) bool) {
	if fn == nil {
		a.authorize.Store(nil)
		return
	}
	a.authorize.Store(&fn)
}

// RevokeTunnel immediately closes inbound sessions belonging to (peer, tunnelID)
// without disturbing any other tunnel sharing the same peer.
func (a *Acceptor) RevokeTunnel(peer, tunnelID core.NodeID) {
	a.mu.Lock()
	var revoked []acceptedSession
	for _, s := range a.sessions {
		if (peer == "" || s.Peer() == peer) && s.TunnelID() == tunnelID {
			revoked = append(revoked, s)
		}
	}
	a.mu.Unlock()
	for _, s := range revoked {
		a.log.Info("tunnel access revoked; closing session", "peer", s.Peer(), "tunnel", tunnelID)
		s.revoke()
	}
}

// Handle authenticates one accepted connection and attaches it to a
// session. It consumes conn and returns when the handshake is done.
func (a *Acceptor) Handle(ctx context.Context, conn transport.Conn, meta PathMeta) error {
	var (
		join        acceptedSession
		waitPending *pendingSession
		reserved    *pendingSession
		reservedID  crypto.SessionID
		peerID      core.NodeID
	)
	done := boundHandshake(ctx, conn)
	acc, err := a.responder.Respond(conn, func(pub ed25519.PublicKey, h crypto.Hello) crypto.Welcome {
		var ok bool
		peerID, ok = a.peers.Load().IDOf(pub)
		if !ok {
			return crypto.Welcome{Status: crypto.StatusRejected}
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		existing := a.sessions[h.SessionID]
		if h.Flags&(crypto.FlagJoin|crypto.FlagRotate) != 0 {
			// A path may only join a session of the same peer AND same tunnel scope.
			if existing != nil && existing.PeerKey().Equal(pub) {
				if existing.TunnelID() != h.TunnelID {
					return crypto.Welcome{Status: crypto.StatusRejected}
				}
				join = existing
				return crypto.Welcome{Status: crypto.StatusOK, Caps: existing.Caps()}
			}
			if p := a.pending[h.SessionID]; p != nil && p.peerKey.Equal(pub) {
				if p.tunnelID != h.TunnelID {
					return crypto.Welcome{Status: crypto.StatusRejected}
				}
				waitPending = p
				return crypto.Welcome{Status: crypto.StatusOK, Caps: p.caps}
			}
			return crypto.Welcome{Status: crypto.StatusUnknownSession}
		}
		if existing != nil || a.pending[h.SessionID] != nil || a.closed {
			return crypto.Welcome{Status: crypto.StatusRejected}
		}
		if fnPtr := a.authorize.Load(); fnPtr != nil && *fnPtr != nil {
			if !(*fnPtr)(peerID, h.TunnelID) {
				return crypto.Welcome{Status: crypto.StatusRejected}
			}
		}
		caps := h.Caps & a.cfg.Caps
		if h.TunnelID != "" && h.Caps&crypto.CapTunnelScope != 0 {
			caps |= crypto.CapTunnelScope
		}
		reserved = &pendingSession{peerKey: pub, tunnelID: h.TunnelID, caps: caps, ready: make(chan struct{})}
		reservedID = h.SessionID
		a.pending[h.SessionID] = reserved
		return crypto.Welcome{Status: crypto.StatusOK, Caps: caps}
	})
	done()
	if err != nil {
		if reserved != nil {
			a.releasePending(reservedID, reserved, nil)
		}
		_ = conn.Close()
		return fmt.Errorf("accept %s: %w", meta, err)
	}
	if acc.Hello.NodeID != peerID {
		a.log.Warn("peer claims a different node id", "peer", peerID, "claimed", acc.Hello.NodeID)
	}
	if waitPending != nil {
		select {
		case <-waitPending.ready:
			join = waitPending.sess
		case <-ctx.Done():
			_ = conn.Close()
			return ctx.Err()
		}
		if join == nil {
			_ = conn.Close()
			return errors.New("session: initial session failed before join attached")
		}
	}
	if join != nil {
		return join.addInbound(conn, acc.Ciphers, meta)
	}
	return a.startSession(acc, conn, peerID, meta, reservedID, reserved)
}

func (a *Acceptor) releasePending(id crypto.SessionID, p *pendingSession, s acceptedSession) {
	a.mu.Lock()
	if a.pending[id] == p {
		delete(a.pending, id)
	}
	p.sess = s
	close(p.ready)
	a.mu.Unlock()
}

// newSession builds the inbound session for a Hello without JOIN.
func (a *Acceptor) newSession(acc crypto.Accepted, conn transport.Conn, peerID core.NodeID, meta PathMeta) (acceptedSession, error) {
	caps := acc.Hello.Caps & a.cfg.Caps
	if acc.Hello.TunnelID != "" && acc.Hello.Caps&crypto.CapTunnelScope != 0 {
		caps |= crypto.CapTunnelScope
	}
	if caps&crypto.CapMultipath != 0 {
		s := newMPSession(a.cfg.Conn, Responder, acc.Hello.SessionID, peerID, acc.PeerKey, caps)
		s.tunnelID = acc.Hello.TunnelID
		if _, err := s.addPath(conn, acc.Ciphers, meta); err != nil {
			_ = s.Close()
			return nil, err
		}
		return s, nil
	}
	if !streamCapable(conn) {
		_ = conn.Close()
		return nil, errNeedsV2
	}
	rc, err := NewResumableConn(a.cfg.Conn)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := rc.AddPath(newStreamRecordConn(conn, acc.Ciphers), meta); err != nil {
		_ = rc.Close()
		return nil, err
	}
	s, err := newMuxSession(rc, Responder, acc.Hello.SessionID, peerID, acc.PeerKey, caps)
	if err != nil {
		_ = rc.Close()
		return nil, err
	}
	s.tunnelID = acc.Hello.TunnelID
	return s, nil
}

func (a *Acceptor) startSession(acc crypto.Accepted, conn transport.Conn, peerID core.NodeID, meta PathMeta, reservedID crypto.SessionID, reserved *pendingSession) error {
	s, err := a.newSession(acc, conn, peerID, meta)
	if err != nil {
		if reserved != nil {
			a.releasePending(reservedID, reserved, nil)
		}
		return err
	}
	id := s.ID()
	a.mu.Lock()
	if a.closed || a.sessions[id] != nil {
		if reserved != nil && a.pending[reservedID] == reserved {
			delete(a.pending, reservedID)
			close(reserved.ready)
		}
		a.mu.Unlock()
		_ = s.Close()
		return errors.New("session: duplicate session id or acceptor closed")
	}
	a.sessions[id] = s
	if reserved != nil {
		if a.pending[reservedID] == reserved {
			delete(a.pending, reservedID)
		}
		reserved.sess = s
		close(reserved.ready)
	}
	a.wg.Add(1)
	a.mu.Unlock()
	go func() {
		defer a.wg.Done()
		<-s.Done()
		a.mu.Lock()
		if a.sessions[id] == s {
			delete(a.sessions, id)
		}
		a.mu.Unlock()
	}()
	a.log.Info("inbound session", "peer", peerID, "via", meta, "version", s.Version())
	a.cfg.OnSession(s)
	return nil
}

// Sessions returns the open inbound sessions.
func (a *Acceptor) Sessions() []PeerSession {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]PeerSession, 0, len(a.sessions))
	for _, s := range a.sessions {
		out = append(out, s)
	}
	return out
}

// Close closes every inbound session and waits for them.
func (a *Acceptor) Close() error {
	a.mu.Lock()
	a.closed = true
	all := make([]acceptedSession, 0, len(a.sessions))
	for _, s := range a.sessions {
		all = append(all, s)
	}
	a.mu.Unlock()
	// Start bounded v2 close handshakes together, so silent peers
	// cost one grace interval rather than one per session.
	for _, s := range all {
		if mp, ok := s.(*MPSession); ok {
			mp.shutdown(ErrClosed, frame.CloseShutdown, true)
		}
	}
	for _, s := range all {
		_ = s.Close()
	}
	a.wg.Wait()
	return nil
}
