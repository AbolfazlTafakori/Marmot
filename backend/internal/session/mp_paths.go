package session

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/transport"
)

// pathID names a path by its handshake hash (spec §11.1).
func pathID(keys crypto.CipherPair) uint64 { return binary.BigEndian.Uint64(keys.Binding[:8]) }

// addPath attaches a handshaken path and starts its reader and writer.
// The session owns conn from here on, including on error.
func (s *MPSession) addPath(conn transport.Conn, keys crypto.CipherPair, meta PathMeta) (*mpPath, error) {
	return s.attachPath(conn, keys, meta, 0)
}

func (s *MPSession) attachPath(conn transport.Conn, keys crypto.CipherPair, meta PathMeta, floor int) (*mpPath, error) {
	rc, datagram, maxBody := newPathConn(conn, keys)
	id := pathID(keys)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = rc.Close()
		return nil, ErrClosed
	}
	if s.paths[id] != nil {
		s.mu.Unlock()
		_ = rc.Close()
		return nil, errDuplicatePath
	}
	p := newMPPath(id, meta, rc, datagram, maxBody, time.Now())
	if _, unpaced := conn.(transport.Unpaced); unpaced && datagram {
		p.pace, p.tokens, p.paceAt = true, float64(paceBurst*maxBody), time.Now()
	}
	if !datagram {
		p.tcp.count = transport.NewTCPCounter(conn)
	}
	// Avoid blocking ACKs behind a full initial window on nested transports.
	if !datagram || p.quicDatagrams() {
		p.cwnd = p.windowFloor()
	}
	p.needProbe = true // measure RTT at once
	p.rotatePending, p.rotateFloor = floor > 0, floor
	s.paths[id] = p
	s.lastJoin = p.created
	if s.resumeTimer != nil {
		s.resumeTimer.Stop()
		s.resumeTimer = nil
	}
	s.reorderLocked()
	s.recoverFallbackLocked(p)
	s.wg.Add(2)
	s.mu.Unlock()

	s.log.Debug("path added", "path", fmt.Sprintf("%016x", id), "via", meta, "datagram", datagram)
	go s.readLoop(p)
	go s.writeLoop(p)
	return p, nil
}

// addInbound implements acceptedSession.
func (s *MPSession) addInbound(conn transport.Conn, keys crypto.CipherPair, meta PathMeta) error {
	_, err := s.addPath(conn, keys, meta)
	return err
}

// Join implements PeerSession. With rotate, the first-ranked path drains
// once the new path is up (ADR-0013 §10).
func (s *MPSession) Join(ctx context.Context, conn transport.Conn, meta PathMeta, rotate bool) error {
	if s.role != Initiator {
		_ = conn.Close()
		return ErrNotInitiator
	}
	floor := 0
	flags := crypto.FlagJoin
	if rotate {
		flags |= crypto.FlagRotate
		s.mu.Lock()
		floor = s.establishedCountLocked()
		s.mu.Unlock()
	}
	hello := crypto.Hello{Flags: flags, SessionID: s.id, NodeID: s.localID, Caps: s.caps, TunnelID: s.tunnelID}
	keys, _, err := clientHandshake(ctx, conn, s.local, s.peerKey, hello)
	if err != nil {
		return fmt.Errorf("join %s: %w", meta, err)
	}
	_, err = s.attachPath(conn, keys, meta, floor)
	return err
}

// Pending replacements are not additional capacity until confirmed.
func (s *MPSession) establishedCountLocked() int {
	n := 0
	for _, p := range s.paths {
		if !p.dead && !p.draining && !p.rotatePending {
			n++
		}
	}
	return n
}

// A successful handshake alone does not prove that the replacement can
// deliver session traffic. Only a fresh ACK authorizes retiring an old path.
func (s *MPSession) finishRotationLocked(p *mpPath, now time.Time) {
	if !p.rotatePending || !p.anyAcked || !p.healthy() || s.paths[p.id] != p || s.closed {
		return
	}
	p.rotatePending = false
	// A failure or explicit retirement during the handshake already
	// consumed the slot. Never retire a second path for the same slot.
	if s.establishedCountLocked() <= p.rotateFloor {
		return
	}
	// If another path is already failing, use the replacement for
	// that slot instead of retiring a healthy path and then losing two.
	// Prefer an earlier generation when concurrent joins complete out of order.
	var victim *mpPath
	for _, q := range s.order {
		if q == p || q.rotatePending || q.draining || q.dead {
			continue
		}
		if victim == nil || q.suspect && !victim.suspect || (q.suspect == victim.suspect && victim.created.After(p.created) && !q.created.After(p.created)) {
			victim = q
		}
	}
	if victim != nil {
		victim.draining, victim.drainSince = true, now
		s.reorderLocked()
		signal(victim.wake)
	}
}

// reorderLocked recomputes the scheduling order of the paths.
func (s *MPSession) reorderLocked() {
	s.order = s.order[:0]
	for _, p := range s.paths {
		s.order = append(s.order, p)
	}
	slices.SortFunc(s.order, pathLess(s.ranks))
	for i, p := range s.order {
		p.order = i
	}
	list := slices.Clone(s.order)
	s.wakeList.Store(&list)
	// Publish the new limit immediately. Invalidating on every reorder
	// would force concurrent senders back through the session mutex.
	if !s.closed && s.datagramsOK() {
		s.dgBudget.Store(int32(s.dgBudgetLocked()))
	} else {
		s.dgBudget.Store(0)
	}
}

// wakeWriters wakes every path writer. It does not block and may be
// called with or without the lock.
func (s *MPSession) wakeWriters() {
	for _, p := range *s.wakeList.Load() {
		signal(p.wake)
	}
}

// bestSuspectLocked is the path to carry data when none is healthy: a
// suspect path that has received something since it turned suspect (its
// peer still reaches it) before one that has not, then the one that
// received most recently. Rank or the last acknowledgement would pick a
// busy path that just died over an idle one that is alive. It is nil while
// some path is healthy.
func (s *MPSession) bestSuspectLocked() *mpPath {
	var best *mpPath
	alive := func(q *mpPath) bool { return q.lastRecv.After(q.suspectAt) }
	for _, q := range s.order {
		if q.healthy() {
			return nil
		}
		if !q.suspect || q.draining || q.dead {
			continue
		}
		switch {
		case best == nil:
			best = q
		case alive(q) != alive(best):
			if alive(q) {
				best = q
			}
		case q.lastRecv.After(best.lastRecv):
			best = q
		}
	}
	return best
}

// healthyDirectLocked reports whether a direct path can take data.
func (s *MPSession) healthyDirectLocked() bool {
	for _, p := range s.order {
		if p.healthy() && !p.relayed {
			return true
		}
	}
	return false
}

// usableLocked reports whether p may carry new data under the relay rule:
// relayed paths only while no direct path is healthy.
func (s *MPSession) usableLocked(p *mpPath, direct bool) bool {
	return p.healthy() && (!p.relayed || !direct)
}

// eligibleNewLocked reports whether p should take new stream data now.
// In warm-standby mode (TargetActiveLanes <= 1), it uses min-RTT waterfall:
// p takes data only when every better usable path is full.
// In active-active mode (TargetActiveLanes >= 2), up to TargetActiveLanes
// healthy usable paths carry new payload concurrently, balanced by in-flight
// load and bounded against severe RTT asymmetry to prevent reorder stalls.
func (s *MPSession) eligibleNewLocked(p *mpPath) bool {
	direct := s.healthyDirectLocked()
	if !s.usableLocked(p, direct) {
		// With no healthy path at all, the suspect one acknowledged most
		// recently keeps carrying: on a lossy path suspicion comes and
		// goes, and waiting out each probe would stall every stream.
		return p == s.bestSuspectLocked()
	}
	target := s.activeLimitLocked()
	if target <= 1 && s.trial.active == 0 {
		for _, q := range s.order {
			if q == p {
				return true
			}
			if s.usableLocked(q, direct) && q.hasRoom() {
				return false
			}
		}
		return true
	}

	// Active-active mode: allow the top `target` usable paths to stripe new
	// payload concurrently when they have room and aren't severely lagging
	// behind the best usable path.
	const activeBalanceSlack = 32 << 10
	usableRank := 0
	var best *mpPath
	for _, q := range s.order {
		if !s.usableLocked(q, direct) {
			continue
		}
		if best == nil {
			best = q
		}
		if q == p {
			if usableRank < target {
				if best == p || !best.hasRoom() {
					return true
				}
				// An idle lane can have one delayed ACK in its first RTT sample.
				// Allow one ACK interval before suppressing that lane.
				if best.hasRTT && p.hasRTT && best.srtt > 0 && p.srtt > max(3*best.srtt, best.srtt+maxAckDelay) {
					return false
				}
				return p.inflight <= best.inflight+activeBalanceSlack
			}
			// Beyond target active lanes: act as overflow / warm-standby.
			return false
		}
		usableRank++
	}
	return false
}

// otherHealthyLocked requires space to retransmit on the alternative.
func (s *MPSession) otherHealthyLocked(p *mpPath) bool {
	for _, q := range s.order {
		if q != p && q.healthy() && q.hasRoom() {
			return true
		}
	}
	return false
}

// pathFailed removes p: its unacknowledged frames go to other paths. If no
// path is left, the resume timer starts.
func (s *MPSession) pathFailed(p *mpPath, cause error) {
	s.mu.Lock()
	// A reader may have made progress after housekeeping released mu.
	if p.dead || (errors.Is(cause, errPathTimeout) && !s.stalledLocked(p, time.Now())) {
		s.mu.Unlock()
		return
	}
	if p.retireSent && errors.Is(cause, io.EOF) {
		cause = errPathRetired
	}
	// All authenticated carrier losses are soft scheduling evidence. Only
	// the node can decide whether a configured endpoint supports a hard
	// refusal check. A datagram loss must not overwrite an ongoing check.
	if s.tunnelID != "" && s.role == Initiator &&
		!p.draining && p.anyAcked && !errors.Is(cause, errPathRetired) && !errors.Is(cause, errPathTimeout) {
		s.lastLoss = time.Now()
		if !p.datagram {
			s.brokenID, s.brokenAt, s.checkStarted = p.id, s.lastLoss, time.Time{}
		}
	}
	p.dead = true
	if p.lastRecv.After(s.lastHeard) {
		s.lastHeard = p.lastRecv
	}
	wasFirst := len(s.order) > 0 && s.order[0] == p
	delete(s.paths, p.id)
	for _, sp := range p.sent {
		if sp.acked || sp.lost {
			continue
		}
		if !sp.requeued {
			s.framesLostLocked(sp.frames, 0)
		}
		p.settle(sp)
		sp.lost = true
	}
	p.pruneSent(s.releaseSent)
	p.repairQ = nil
	s.reorderLocked()
	if len(s.paths) == 0 {
		s.armResumeLocked()
	}
	// A suspect path already logged its failover when it turned suspect.
	var next *PathMeta
	if wasFirst && !p.suspect && len(s.order) > 0 && s.order[0].healthy() {
		next = &s.order[0].meta
	}
	closed := s.closed
	info := p.info(wasFirst)
	s.mu.Unlock()
	close(p.gone)
	_ = p.conn.Close()
	s.wakeWriters()
	if closed {
		return
	}
	if errors.Is(cause, errPathRetired) {
		s.log.Debug("path retired", "via", p.meta)
	} else {
		s.log.Info("path down", "via", p.meta, "active", wasFirst, "err", cause)
		if next != nil {
			// As in v1: the path that carried most traffic is gone and the
			// next one leads now.
			s.log.Info("failover", "via", *next)
		}
	}
	if s.cfg.OnPathDown != nil {
		s.cfg.OnPathDown(info, cause)
	}
}

func (s *MPSession) armResumeLocked() {
	if s.resumeTimer != nil || s.closed {
		return
	}
	s.resumeEpoch++
	epoch := s.resumeEpoch
	s.resumeTimer = time.AfterFunc(s.cfg.ResumeTimeout, func() {
		s.expireResume(epoch)
	})
}

func (s *MPSession) expireResume(epoch uint64) {
	s.mu.Lock()
	// Stop cannot recall an already running callback. Match the exact
	// outage and commit closure before a new Join can take the lock.
	if epoch != s.resumeEpoch || s.resumeTimer == nil || len(s.paths) != 0 || s.closed {
		s.mu.Unlock()
		return
	}
	s.shutdownLocked(ErrResumeTimeout, frame.CloseNormal, false)
	s.log.Warn("session resume timeout", "timeout", s.cfg.ResumeTimeout)
}
