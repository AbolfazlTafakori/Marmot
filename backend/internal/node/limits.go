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

// shapedStream enforces atomic per-peer hard quota and token-bucket rate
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
	return s.readPayload(len(b), func(raw session.Stream, limit int) (int, error) { return raw.Read(b[:limit]) })
}

// ReadBuf implements core.BufReader.
func (s *shapedStream) ReadBuf(limit int) (*[]byte, error) {
	var bp *[]byte
	n, err := s.readPayload(limit, func(raw session.Stream, limit int) (int, error) {
		var err error
		if r, ok := raw.(core.BufReader); ok {
			bp, err = r.ReadBuf(limit)
		} else {
			b := core.GetBuf(limit)
			var n int
			if n, err = raw.Read(*b); n > 0 {
				*b = (*b)[:n]
				bp = b
			} else {
				core.PutBuf(b)
			}
		}
		if bp == nil {
			return 0, err
		}
		return len(*bp), err
	})
	if n == 0 { // nothing came, or the quota refuses what did
		core.PutBuf(bp)
		bp = nil
	}
	return bp, err
}

// Read before reserving so an idle socket cannot monopolize credit. All
// scopes admit the same payload or none of it, even on concurrent reads.
// limit is the most bytes read may return, 0 for an indivisible datagram.
func (s *shapedStream) readPayload(limit int, read func(raw session.Stream, limit int) (int, error)) (int, error) {
	var stack [3]*core.QuotaCounter
	counters := stack[:0]
	var raw session.Stream = s
	for {
		layer, ok := raw.(*shapedStream)
		if !ok {
			break
		}
		raw = layer.Stream
		q := layer.quota
		if q == nil {
			continue
		}
		if q.Exceeded() {
			_ = s.Close()
			return 0, ErrPeerQuotaExceeded
		}
		if rem, limited := q.Remaining(); limit > 0 && limited && rem < uint64(limit) {
			if rem == 0 {
				_ = s.Close()
				return 0, ErrPeerQuotaExceeded
			}
			limit = int(rem)
		}
		counters = append(counters, q)
	}
	n, err := read(raw, limit)
	if n <= 0 {
		return n, err
	}
	if !core.ChargeHierarchy(counters, uint64(n)) {
		_ = s.Close()
		return 0, ErrPeerQuotaExceeded
	}
	for layer := s; layer != nil; {
		if layer.limiter != nil {
			if werr := layer.limiter.Wait(layer.ctx, n); werr != nil {
				_ = s.Close()
				return n, werr
			}
		}
		layer, _ = layer.Stream.(*shapedStream)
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
	return s.readPayload(0, func(raw session.Stream, _ int) (int, error) { return session.ReadDatagram(raw, buf) })
}

// NextDatagram is ReadDatagram for callers that keep no buffer.
func (s *shapedStream) NextDatagram() ([]byte, error) {
	var d []byte
	n, err := s.readPayload(0, func(raw session.Stream, _ int) (n int, err error) {
		d, err = session.NextDatagram(raw)
		return len(d), err
	})
	return d[:n], err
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
			if old.quota != nil {
				old.quota.SetLimit(q)
				qc = old.quota
			}
			if old.limiter != nil && rate > 0 {
				old.limiter.SetRate(rate)
				lim = old.limiter
			}
		}
		// Keep a stable counter even before a cap is enabled on live streams.
		if qc == nil {
			qc = core.NewQuotaCounter(q)
		}
		if lim == nil && rate > 0 {
			lim = core.NewRateLimiter(rate)
		}
		out[id] = &peerPolicy{quota: qc, limiter: lim}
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

	n.mu.RLock()
	defer n.mu.RUnlock()
	n.totalsMu.Lock()
	defer n.totalsMu.Unlock()
	tot := n.closed[id].sent + n.closed[id].recv
	for _, ref := range n.liveSessionInventoryLocked() {
		if ref.s.Peer() == id {
			cs := ref.s.Stats()
			tot += cs.SentOff + cs.RecvOff + cs.DatagramBytesSent + cs.DatagramBytesRecv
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
