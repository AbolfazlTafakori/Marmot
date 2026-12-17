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
	quotaBytes uint64
	limiter    *core.RateLimiter
}

type shapedStream struct {
	session.Stream
	ctx     context.Context
	n       *Node
	peer    core.NodeID
	quota   uint64
	limiter *core.RateLimiter
}

func (s *shapedStream) AwaitReply(ctx context.Context) error {
	if a, ok := s.Stream.(awaiter); ok {
		return a.AwaitReply(ctx)
	}
	return nil
}

func (s *shapedStream) checkAndWait(bytes int) error {
	if s.quota > 0 && s.n.peerTotalBytes(s.peer) >= s.quota {
		_ = s.Close()
		return ErrPeerQuotaExceeded
	}
	if s.limiter != nil {
		if err := s.limiter.Wait(s.ctx, bytes); err != nil {
			_ = s.Close()
			return err
		}
	}
	return nil
}

func (s *shapedStream) Read(b []byte) (int, error) {
	if s.quota > 0 && s.n.peerTotalBytes(s.peer) >= s.quota {
		_ = s.Close()
		return 0, ErrPeerQuotaExceeded
	}
	n, err := s.Stream.Read(b)
	if n > 0 && s.limiter != nil {
		if werr := s.limiter.Wait(s.ctx, n); werr != nil {
			_ = s.Close()
			return n, werr
		}
	}
	return n, err
}

func (s *shapedStream) Write(b []byte) (int, error) {
	if err := s.checkAndWait(len(b)); err != nil {
		return 0, err
	}
	return s.Stream.Write(b)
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
		var lim *core.RateLimiter
		if old := prev[id]; old != nil && old.limiter != nil && rate > 0 {
			old.limiter.SetRate(rate)
			lim = old.limiter
		} else if rate > 0 {
			lim = core.NewRateLimiter(rate)
		}
		if q > 0 || lim != nil {
			out[id] = &peerPolicy{quotaBytes: q, limiter: lim}
		}
	}
	return out
}

func (n *Node) peerTotalBytes(id core.NodeID) uint64 {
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
	if pol == nil || pol.quotaBytes == 0 {
		return false
	}
	return n.peerTotalBytes(id) >= pol.quotaBytes
}

func (n *Node) wrapStream(st session.Stream, peer core.NodeID) session.Stream {
	n.mu.RLock()
	pol := n.policies[peer]
	ctx := n.ctx
	n.mu.RUnlock()
	if pol == nil || (pol.quotaBytes == 0 && pol.limiter == nil) {
		return st
	}
	return &shapedStream{
		Stream:  st,
		ctx:     ctx,
		n:       n,
		peer:    peer,
		quota:   pol.quotaBytes,
		limiter: pol.limiter,
	}
}
