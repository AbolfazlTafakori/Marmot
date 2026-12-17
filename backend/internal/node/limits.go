package node

import (
	"context"
	"errors"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/session"
)

// ErrPeerQuotaExceeded is returned when a peer has reached its configured byte quota.
var ErrPeerQuotaExceeded = errors.New("node: peer traffic quota exceeded")

type peerPolicy struct {
	quota   *core.QuotaCounter
	limiter *core.RateLimiter
}

// shapedStream enforces O(1) atomic per-peer hard quota and token-bucket rate
// limits across both byte streams and native UDP DATAGRAM frames without hiding
// session.DatagramStream or TCP half-close (CloseWrite).
type shapedStream struct {
	session.Stream
	ctx     context.Context
	cancel  context.CancelFunc
	quota   *core.QuotaCounter
	limiter *core.RateLimiter
}

var _ session.DatagramStream = (*shapedStream)(nil)

func (s *shapedStream) AwaitReply(ctx context.Context) error {
	if a, ok := s.Stream.(awaiter); ok {
		return a.AwaitReply(ctx)
	}
	return nil
}

func (s *shapedStream) Close() error {
	if s.cancel != nil {
		s.cancel()
	}
	return s.Stream.Close()
}

// CloseWrite forwards half-close through the peer shaping wrapper.
func (s *shapedStream) CloseWrite() error {
	if cw, ok := s.Stream.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return core.ErrHalfCloseUnsupported
}

func (s *shapedStream) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if s.quota.Exceeded() {
		_ = s.Close()
		return 0, ErrPeerQuotaExceeded
	}
	maxRead := len(b)
	if rem, limited := s.quota.Remaining(); limited {
		if rem == 0 {
			_ = s.Close()
			return 0, ErrPeerQuotaExceeded
		}
		if int(rem) < maxRead {
			maxRead = int(rem)
		}
	}
	n, err := s.Stream.Read(b[:maxRead])
	if n > 0 {
		withinCap := s.quota.Charge(uint64(n))
		if s.limiter != nil {
			if werr := s.limiter.Wait(s.ctx, n); werr != nil {
				_ = s.Close()
				return n, werr
			}
		}
		if !withinCap {
			_ = s.Close()
			return n, ErrPeerQuotaExceeded
		}
	}
	return n, err
}

func (s *shapedStream) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	lease, ok := s.quota.Reserve(uint64(len(b)))
	if !ok {
		_ = s.Close()
		return 0, ErrPeerQuotaExceeded
	}
	if s.limiter != nil {
		if err := s.limiter.Wait(s.ctx, len(b)); err != nil {
			lease.Release()
			_ = s.Close()
			return 0, err
		}
	}
	n, err := s.Stream.Write(b)
	lease.Commit(uint64(max(n, 0)))
	return n, err
}

// WriteDatagram preserves native unreliable DATAGRAM framing on the underlying
// session stream while charging payload bytes against peer quota and rate.
func (s *shapedStream) WriteDatagram(scratch, payload []byte) error {
	lease, ok := s.quota.Reserve(uint64(len(payload)))
	if !ok {
		_ = s.Close()
		return ErrPeerQuotaExceeded
	}
	if s.limiter != nil {
		if err := s.limiter.Wait(s.ctx, len(payload)); err != nil {
			lease.Release()
			_ = s.Close()
			return err
		}
	}
	if err := session.WriteDatagram(s.Stream, scratch, payload); err != nil {
		lease.Release()
		return err
	}
	lease.Commit(uint64(len(payload)))
	return nil
}

// ReadDatagram preserves native unreliable DATAGRAM reads on the underlying
// session stream while accounting received payload bytes against peer quota
// and rate.
func (s *shapedStream) ReadDatagram(buf []byte) (int, error) {
	if s.quota.Exceeded() {
		_ = s.Close()
		return 0, ErrPeerQuotaExceeded
	}
	n, err := session.ReadDatagram(s.Stream, buf)
	if err != nil {
		return n, err
	}
	if n > 0 {
		lease, ok := s.quota.Reserve(uint64(n))
		if !ok {
			_ = s.Close()
			return 0, ErrPeerQuotaExceeded
		}
		lease.Commit(uint64(n))
		if s.limiter != nil {
			if werr := s.limiter.Wait(s.ctx, n); werr != nil {
				_ = s.Close()
				return n, werr
			}
		}
	}
	return n, nil
}

func buildPeerPolicies(prev map[core.NodeID]*peerPolicy, c *config.Config) map[core.NodeID]*peerPolicy {
	out := make(map[core.NodeID]*peerPolicy, len(c.Peers))
	for i := range c.Peers {
		p := &c.Peers[i]
		id := core.NodeID(p.ID)
		var q uint64
		if p.Quota > 0 {
			q = uint64(p.Quota)
		}
		rate := int64(p.RateBps)
		var qc *core.QuotaCounter
		var lim *core.RateLimiter
		if old := prev[id]; old != nil {
			if old.quota != nil && q > 0 {
				old.quota.SetLimit(q)
				qc = old.quota
			}
			if old.limiter != nil && rate > 0 {
				old.limiter.SetRate(rate)
				lim = old.limiter
			}
		}
		if qc == nil && q > 0 {
			qc = core.NewQuotaCounter(q)
		}
		if lim == nil && rate > 0 {
			lim = core.NewRateLimiter(rate)
		}
		if qc != nil || lim != nil {
			out[id] = &peerPolicy{quota: qc, limiter: lim}
		}
	}
	return out
}

// peerTotalBytes returns O(1) incremental bytes accounted for id when a peer
// policy counter is active, falling back to session totals otherwise.
func (n *Node) peerTotalBytes(id core.NodeID) uint64 {
	n.mu.RLock()
	pol := n.policies[id]
	n.mu.RUnlock()
	if pol != nil && pol.quota != nil {
		return pol.quota.Used()
	}

	n.totalsMu.Lock()
	tot := n.closed[id].sent + n.closed[id].recv
	n.totalsMu.Unlock()

	n.mu.RLock()
	if l := n.links[id]; l != nil {
		if s := l.session(); s != nil && live(s) {
			cs := s.Stats()
			tot += cs.SentOff + cs.RecvOff
		}
	}
	acc := n.acceptor
	n.mu.RUnlock()
	if acc != nil {
		for _, s := range acc.Sessions() {
			if s.Peer() == id && live(s) {
				cs := s.Stats()
				tot += cs.SentOff + cs.RecvOff
			}
		}
	}
	return tot
}

func (n *Node) peerOverQuota(id core.NodeID) bool {
	n.mu.RLock()
	pol := n.policies[id]
	n.mu.RUnlock()
	if pol == nil || pol.quota == nil {
		return false
	}
	return pol.quota.Exceeded()
}

func (n *Node) wrapStream(st session.Stream, peer core.NodeID) session.Stream {
	n.mu.RLock()
	pol := n.policies[peer]
	baseCtx := n.ctx
	n.mu.RUnlock()
	if pol == nil || (pol.quota == nil && pol.limiter == nil) {
		return st
	}
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	return &shapedStream{
		Stream:  st,
		ctx:     ctx,
		cancel:  cancel,
		quota:   pol.quota,
		limiter: pol.limiter,
	}
}
