package session

import (
	"runtime"
	"time"

	"marmot/internal/frame"
)

// Batching: a writer builds up to maxBatch packets per lock; on a stream
// path they leave in one write. Only packets ready now are batched, so
// batching adds no delay.
const (
	maxBatch      = 8
	maxDgramBatch = 32 // on a path that sends datagrams in batches
	maxBatchBytes = 112 << 10
)

// writeLoop is the only goroutine that writes to p (the v1 invariant:
// readers never write). It sends whatever buildLocked produces and sleeps
// until a wake-up or its next timer.
func (s *MPSession) writeLoop(p *mpPath) {
	defer s.wg.Done()
	var (
		batch  = maxBatch
		bufs   [maxDgramBatch][]byte
		types  [maxDgramBatch]frame.Type
		bodies [maxDgramBatch][]byte
		head   int // room before each body
	)
	if dc, ok := p.conn.(*frame.DatagramConn); ok && dc.Batches() {
		batch = maxDgramBatch
	}
	stream, _ := p.conn.(*frame.Conn)
	tail := 0
	if stream != nil {
		head, tail = frame.RecordHead, frame.RecordTail
	}
	for i := range batch {
		bufs[i] = make([]byte, head+p.maxBody+tail)
	}
	p.fbuf = make([]byte, 0, p.maxBody)
	t := time.NewTimer(time.Hour)
	defer t.Stop()
	for {
		s.mu.Lock()
		// Only this writer advances lastElicit. Failed writes return before
		// the next iteration, so a queued batch cannot count as a sent probe.
		p.flushedElicit = p.lastElicit
		p.writeSince = time.Time{}
		now := time.Now()
		if s.closed {
			s.mu.Unlock()
			s.closePath(p)
			return
		}
		if p.dead {
			s.mu.Unlock()
			return
		}
		if p.peerRetired {
			s.mu.Unlock()
			s.pathFailed(p, errPathRetired)
			return
		}
		s.onTimersLocked(p, now)
		if p.draining && (p.elicitCount == 0 || now.Sub(p.drainSince) >= drainTimeout) {
			p.retireSent = true
			s.mu.Unlock()
			body := frame.CloseBody{Code: frame.CloseRotateComplete}.Append(nil)
			if err := p.conn.WriteRecord(frame.TypeClose, body, 0); err == nil && !p.datagram {
				// Keep reading the opposite direction until the peer has
				// flushed its final batch. A silent peer cannot pin the lane.
				select {
				case <-p.readerDone:
				case <-s.done:
				case <-time.After(closeGrace):
				}
			}
			s.pathFailed(p, errPathRetired)
			return
		}
		n, size := 0, 0
		p.paceRefill(now)
		for n < batch && size < maxBatchBytes {
			typ, body, ok := s.buildLocked(p, now, bufs[n][head:head:head+p.maxBody])
			if !ok {
				if p.hasRoom() && p.paceReady() {
					p.markIdle()
				}
				break
			}
			types[n], bodies[n] = typ, body
			if stream != nil {
				// buildLocked keeps to the room it is given; if it ever
				// had to move, bring the packet back.
				bodies[n] = bufs[n][:head+len(body)]
				if &body[0] != &bufs[n][head] {
					copy(bodies[n][head:], body)
				}
			}
			size += len(body)
			n++
		}
		if n > 0 {
			// Give the signalled secondary writer a scheduling opportunity
			// before a fast origin can monopolize the session lock. Do not
			// block on the secondary or wait for network I/O.
			handoff := len(s.dupQ) > 0 && s.dupQ[len(s.dupQ)-1].origin == p.id && s.dupQ[len(s.dupQ)-1].at.Equal(now)
			p.writeSince = now
			s.mu.Unlock()
			if handoff {
				runtime.Gosched()
			}
			var err error
			if err = writeBatch(p.conn, stream, types[:n], bodies[:n]); err != nil {
				s.pathFailed(p, err)
				return
			}
			continue
		}
		wait := s.nextDeadlineLocked(p, now).Sub(now)
		s.mu.Unlock()
		t.Reset(max(wait, 0))
		select {
		case <-p.wake:
		case <-t.C:
		case <-p.gone:
			return
		case <-s.done:
		}
		if !t.Stop() {
			select {
			case <-t.C:
			default:
			}
		}
	}
}

// writeBatch sends packets built by one writer pass: in a single write on
// a stream path, where bodies have room for the record around them; one
// datagram each otherwise, batched if the transport can.
func writeBatch(conn recordConn, stream *frame.Conn, types []frame.Type, bodies [][]byte) error {
	if stream != nil {
		return stream.WriteRecords(types, bodies)
	}
	if dc, ok := conn.(*frame.DatagramConn); ok && len(types) > 1 && dc.Batches() {
		return dc.WriteRecords(types, bodies)
	}
	for i := range types {
		if err := conn.WriteRecord(types[i], bodies[i], 0); err != nil {
			return err
		}
	}
	return nil
}

// closePath ends p when the session closes: CLOSE to the peer if asked,
// then the connection.
func (s *MPSession) closePath(p *mpPath) {
	s.mu.Lock()
	notify, code, reason := s.notifyPeer && !p.dead, s.closeCode, reasonOf(s.closeErr)
	wasDead := p.dead
	p.dead = true
	s.mu.Unlock()
	if notify {
		body := frame.CloseBody{Code: code, Reason: reason}.Append(nil)
		// On a planned exit shutdown, let the initiator remove this session
		// from routing before Stop returns. Only the responder waits so a
		// simultaneous shutdown cannot leave both ends waiting for EOF.
		waitForPeer := code == frame.CloseRevoked || (code == frame.CloseShutdown && s.Role() == Responder)
		if err := p.conn.WriteRecord(frame.TypeClose, body, 0); err == nil && waitForPeer && !p.datagram {
			// Closing a TCP socket with unread data can reset the peer before
			// it sees the CLOSE record. Let its reader process CLOSE and end the
			// stream. shutdown's closeGrace timer bounds a silent peer.
			<-p.readerDone
		}
	}
	_ = p.conn.Close()
	if !wasDead {
		close(p.gone)
	}
}

// A cold or high-variance path can have a PTO longer than the silence
// threshold. Rescue its bytes on a usable alternative before the final
// retirement check. Subsequent probes retain normal exponential backoff.
func (s *MPSession) probeDeadlineLocked(p *mpPath) (time.Time, bool) {
	d, armed := p.ptoDeadline()
	if !armed || p.ptoCount != 0 || p.datagram || s.cfg.DeadAfter <= 0 || len(s.order) < 2 {
		return d, armed
	}
	budget := s.cfg.DeadAfter / 2
	if p.pto() <= budget || !s.otherHealthyLocked(p) {
		return d, armed
	}
	return p.progressBase().Add(budget), true
}

// onTimersLocked runs the loss and probe timers of p (spec §11.4).
func (s *MPSession) onTimersLocked(p *mpPath, now time.Time) {
	if !p.lossTime.IsZero() && !now.Before(p.lossTime) {
		s.detectLostLocked(p, now)
	}
	d, ok := s.probeDeadlineLocked(p)
	if !ok || now.Before(d) {
		return
	}
	p.ptoCount++
	p.lastPTO = now
	p.needProbe = true
	if !p.suspect {
		wasFirst := len(s.order) > 0 && s.order[0] == p
		p.suspect, p.suspectAt = true, now
		s.reorderLocked()
		// On a lossy path suspicion can come and go many times a second:
		// report a failover once per path per failoverQuiet, the rest at
		// debug level.
		report := wasFirst && now.Sub(p.lastFailover) >= failoverQuiet
		if report {
			p.lastFailover = now
		}
		if wasFirst {
			// The failover of v2: the leading path stopped being
			// acknowledged and its traffic moves to the next healthy path,
			// or to one the link adds now (a relay, say).
			via := any("none healthy yet")
			if next := s.order[0]; next.healthy() {
				via = next.meta
			}
			if report {
				s.log.Info("failover", "from", p.meta, "via", via)
			} else {
				s.log.Debug("failover", "from", p.meta, "via", via)
			}
		}
		if cb := s.cfg.OnPathSuspect; cb != nil {
			info := p.info(report)
			go cb(info)
		}
	}
	s.rescueOnProbeLocked(p)
	s.wakeWriters()
}

// An ordered carrier already retransmits a stalled write. Replaying a whole
// window into that same queue delays the probe and the ACKs behind it.
// Keep ownership on the original path until another lane can carry it.
func (s *MPSession) rescueOnProbeLocked(p *mpPath) {
	if !p.datagram && !s.otherHealthyLocked(p) {
		p.fallbackPending = true
		return
	}
	s.requeueOutstandingLocked(p)
}

// Only replay recoverable frames. framesLostLocked excludes DATAGRAMs.
func (s *MPSession) requeueOutstandingLocked(p *mpPath) {
	p.fallbackPending = false
	for _, sp := range p.sent {
		if sp.ackEliciting && !sp.acked && !sp.lost && !sp.requeued {
			sp.requeued = true
			s.framesLostLocked(sp.frames, p.id)
		}
	}
}

// carriesLocked reports whether p may take frames other than PING and
// ACK now. A suspect path does not, while another path is healthy: what
// it would carry could be lost again (a probe packet would otherwise pick
// up the very control frames requeued from it).
func (s *MPSession) carriesLocked(p *mpPath) bool {
	if p.draining {
		return false
	}
	if p.suspect {
		return p == s.bestSuspectLocked() && (p.hasRoom() || p.needProbe)
	}
	return p.hasRoom()
}

// failoverQuiet spaces the failover reports of one path.
const failoverQuiet = 10 * time.Second

// On a managed TCP link the initiator probes at the configured interval.
// Its PING and our ACK already exercise both directions. Avoid a second
// independent probe train while receiving traffic, but sample our own RTT
// periodically. An outstanding write always uses the normal PTO instead.
func (s *MPSession) keepaliveAtLocked(p *mpPath) time.Time {
	interval := s.cfg.ProbeInterval
	due := p.lastElicit.Add(interval)
	if s.role != Responder || p.datagram || p.meta.Transport != "managed-tcp" || !p.anyAcked || p.suspect || p.draining {
		return due
	}
	// A quiet peer still gets probed before the silence watchdog.
	quiet := min(interval+interval/2, s.cfg.DeadAfter/2)
	if quiet <= interval {
		return due
	}
	next := p.lastRecv.Add(quiet)
	if latest := p.lastElicit.Add(4 * interval); next.After(latest) {
		next = latest
	}
	if next.After(due) {
		return next
	}
	return due
}

// nextDeadlineLocked is when p's writer must look again without a wake-up.
func (s *MPSession) nextDeadlineLocked(p *mpPath, now time.Time) time.Time {
	next := now.Add(time.Second)
	earlier := func(t time.Time) {
		if !t.IsZero() && t.Before(next) {
			next = t
		}
	}
	if p.ackPending > 0 {
		earlier(p.ackDue)
	}
	earlier(p.lossTime)
	if d, ok := s.probeDeadlineLocked(p); ok {
		earlier(d)
	}
	if p.elicitCount == 0 {
		earlier(s.keepaliveAtLocked(p))
	}
	if p.draining {
		earlier(p.drainSince.Add(drainTimeout))
	}
	if w := p.paceWait(); w > 0 {
		earlier(now.Add(w))
	}
	return next
}

// buildLocked assembles the next packet for p into dst, if there is
// anything to send, and records it as sent.
//
// Pacing holds back data only. ACKs and probes always leave: an ACK that
// waited for the budget of a lane that sends little would stall the peer.
func (s *MPSession) buildLocked(p *mpPath, now time.Time, dst []byte) (frame.Type, []byte, bool) {
	paced := p.paceReady()
	ackDue := p.ackNow || (p.ackPending > 0 && !now.Before(p.ackDue))
	keepalive := p.elicitCount == 0 && !now.Before(s.keepaliveAtLocked(p))
	if !paced && !ackDue && !p.needProbe && !keepalive {
		return 0, nil, false
	}
	if paced && len(p.repairQ) > 0 && !p.suspect {
		return s.buildRepairLocked(p, now, dst)
	}
	fecSource := p.datagram && s.fecEnc.Enabled() && p.maxBody > fecReserve+64
	// Frames go straight behind the packet header. A FEC source needs them
	// apart: its symbol is made of them.
	pn := p.nextPN
	limit := p.maxBody
	frames := frame.AppendPacketHeader(dst, pn)
	if fecSource {
		limit, frames = p.maxBody-fecReserve, p.fbuf[:0]
	}
	withAck := p.ackStale
	if withAck {
		frames = s.appendAckLocked(frames, p, now)
	}
	sp := s.newSentLocked()
	fr := sp.frames[:0]
	if paced && s.carriesLocked(p) {
		frames, fr = s.appendCtrlLocked(frames, fr, limit)
		frames, fr = s.appendRetxLocked(p, frames, fr, limit)
		frames, fr = s.appendDupLocked(p, frames, fr, limit, now)
		if s.eligibleNewLocked(p) {
			if s.dgPending.Load() {
				frames, fr = s.appendDatagramsLocked(frames, fr, limit)
			}
			if !p.datagram && p.meta.Transport == "managed-tcp" {
				// Bound new stream data only. Control records, repairs and
				// indivisible datagrams still have the full record budget.
				limit = min(limit, max(4096, p.cwnd-p.inflight))
			}
			if len(frames) < limit {
				frames, fr = s.appendNewLocked(p, frames, fr, limit, now)
			}
		}
	}
	eliciting := len(fr) > 0
	if !eliciting && (p.needProbe || keepalive) {
		frames = frame.AppendPing(frames)
		eliciting = true
	}
	if !eliciting && (!withAck || !ackDue) {
		sp.frames = fr
		s.releaseSent(sp)
		return 0, nil, false
	}
	if withAck {
		p.ackPending, p.ackNow, p.ackDue, p.ackStale = 0, false, time.Time{}, false
		p.ackSentAt = now
	}
	if eliciting {
		p.needProbe = false
	}
	p.nextPN++
	typ, body := frame.TypePacket, frames
	if fecSource && eliciting {
		s.fecSym = frame.AppendFECSymbol(s.fecSym[:0], p.id, pn, frames)
		group, ix := s.fecEnc.Add(s.fecSym)
		body = append(frame.FECSource{PN: pn, Group: group, Index: ix}.Append(dst), frames...)
		typ = frame.TypePacketFEC
	} else if fecSource {
		body = append(frame.AppendPacketHeader(dst, pn), frames...)
	}
	if fecSource {
		p.fbuf = frames[:0]
	}

	if p.pace && eliciting {
		p.tokens -= float64(len(body))
	}
	sp.pn, sp.at, sp.size, sp.ackEliciting, sp.frames = pn, now, len(body), eliciting, fr
	p.stampSend(sp, now)
	p.track(sp)
	if typ == frame.TypePacketFEC {
		s.afterFECSourceLocked(p)
	}
	return typ, body, true
}

// appendAckLocked appends an ACK for the packets received on p.
func (s *MPSession) appendAckLocked(b []byte, p *mpPath, now time.Time) []byte {
	spans := p.recvd.spans()
	var ranges [frame.MaxAckRanges]frame.AckRange
	n := 0
	for i := len(spans) - 1; i >= 0 && n < len(ranges); i-- {
		ranges[n] = frame.AckRange{Lo: spans[i].lo, Hi: spans[i].hi - 1}
		n++
	}
	if n == 0 {
		return b
	}
	delay := now.Sub(p.largestAt)
	return frame.AppendAck(b, uint64(max(delay, 0)/time.Microsecond), ranges[:n])
}

// ctrlSize bounds the encoding of any control frame.
const ctrlSize = 1 + 10 + 10

// appendCtrlLocked appends owed control frames that still apply.
func (s *MPSession) appendCtrlLocked(b []byte, fr []sentFrame, limit int) ([]byte, []sentFrame) {
	kept := s.ctrlQ[:0]
	for i, it := range s.ctrlQ {
		if len(b)+ctrlSize > limit {
			kept = append(kept, s.ctrlQ[i:]...)
			break
		}
		st := s.streams[it.sid]
		switch it.kind {
		case fkMaxData:
			b = frame.AppendMaxData(b, s.recvMax)
			s.maxDataPend = false
		case fkMaxStreamData:
			if st == nil || !st.maxPending {
				continue
			}
			b = frame.AppendMaxStreamData(b, st.id, st.recvMax)
			st.maxPending = false
		case fkStop:
			if st == nil || !st.stopPending {
				continue
			}
			b = frame.AppendStop(b, st.id)
			st.stopPending = false
		case fkReset:
			if st == nil || !st.resetQd {
				continue
			}
			b = frame.AppendReset(b, st.id, st.resetCode, st.sentOff)
			st.resetQd = false
		}
		fr = append(fr, sentFrame{kind: it.kind, sid: it.sid})
		if st != nil {
			s.maybeFreeLocked(st)
		}
	}
	s.ctrlQ = kept
	return b, fr
}
