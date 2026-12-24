package session

import (
	"net"
	"time"

	"marmot/internal/frame"
)

// minStreamFrame is the least room worth starting a STREAM frame in.
const minStreamFrame = 32

// A continuously backlogged stream can otherwise wait for thousands of
// small replies between two records. Classify only after its normal turn
// and only while the ordinary queue is deep. No extra stream credits.
const sustainedBacklog = 64 << 10
const busyQueue = 64

// Accumulate the sustained share across records instead of producing
// a tiny write on every stream record. Credit is local to this session,
// bounded by one record and never increases transport or flow-control
// limits. A full record must still be available to ordinary flows.
func (s *MPSession) sustainedRoom(room int) int {
	sustained, ordinary := len(s.sustainedQ), len(s.sendQ)
	if sustained == 0 || ordinary == 0 {
		s.sustainedCredit = 0
		return room
	}
	if room < minStreamFrame {
		return 0
	}
	share := int(int64(room) * int64(sustained) / int64(sustained+ordinary))
	floor := max(1, room/16)
	s.sustainedCredit = min(s.sustainedCredit, room-1)
	s.sustainedCredit += min(room-floor, max(floor, share))
	if s.sustainedCredit < room {
		return 0
	}
	s.sustainedCredit -= room
	return room
}

// appendRetxLocked appends lost stream bytes. A path skips bytes lost on
// itself while another healthy path has room: they go elsewhere first.
func (s *MPSession) appendRetxLocked(p *mpPath, b []byte, fr []sentFrame, limit int) ([]byte, []sentFrame) {
	if len(s.retxQ) == 0 {
		return b, fr
	}
	other := s.otherHealthyLocked(p)
	kept := s.retxQ[:0]
	for _, st := range s.retxQ {
		if st.freed || !st.hasRetx() {
			st.retxQd = false
			continue
		}
		if (st.retxAvoid == p.id && other) || limit-len(b) < minStreamFrame {
			kept = append(kept, st)
			continue
		}
		b, fr = s.appendStreamRetx(st, b, fr, limit)
		if st.hasRetx() {
			kept = append(kept, st)
		} else {
			st.retxQd = false
		}
	}
	clear(s.retxQ[len(kept):])
	s.retxQ = kept
	return b, fr
}

func (s *MPSession) appendStreamRetx(st *mpStream, b []byte, fr []sentFrame, limit int) ([]byte, []sentFrame) {
	for {
		sp, ok := st.retx.first()
		if !ok {
			break
		}
		room := limit - len(b) - frame.StreamOverhead(st.id, sp.lo, int(sp.hi-sp.lo))
		if room <= 0 {
			return b, fr
		}
		n := min(int(sp.hi-sp.lo), room)
		end := sp.lo + uint64(n)
		fin := st.finWanted && st.finSent && end == st.writeOff && !st.finAcked
		b = frame.AppendStreamHeader(b, st.id, sp.lo, fin, n)
		b = st.sbuf.AppendRange(b, int(sp.lo-st.ackBase), n)
		st.retx.remove(sp.lo, end)
		if fin {
			st.finRetx = false
		}
		fr = append(fr, sentFrame{kind: fkStream, sid: st.id, off: sp.lo, n: n, fin: fin})
	}
	if st.finRetx && limit-len(b) >= frame.StreamOverhead(st.id, st.writeOff, 0) {
		b = frame.AppendStreamHeader(b, st.id, st.writeOff, true, 0)
		fr = append(fr, sentFrame{kind: fkStream, sid: st.id, off: st.writeOff, fin: true})
		st.finRetx = false
	}
	return b, fr
}

// appendNewLocked schedules OPEN prefixes before VIP and bulk payload.
// VIP gets up to 75% of the remaining room when bulk streams are queued.
func (s *MPSession) appendNewLocked(p *mpPath, b []byte, fr []sentFrame, limit int, now time.Time) ([]byte, []sentFrame) {
	queues := [...]*[]*mpStream{&s.openQ, &s.vipQ, &s.sustainedQ, &s.sendQ}
	for qi, qp := range queues {
		// Serve the other class in the same record if the selected
		// queue drains or only holds cancelled streams.
		if qi == 2 && s.sustainedRoom(limit-len(b)) == 0 {
			queues[2], queues[3] = queues[3], queues[2]
			qp = queues[2]
		}
		q := *qp
		qLimit := limit
		opening := qi == 0
		if opening && (len(s.sendQ)+len(s.sustainedQ) > 0 || len(s.vipQ) > 0) {
			// A burst of OPENs can consume at most a quarter of the
			// available record when established streams are queued.
			qLimit = min(limit, len(b)+max(minStreamFrame, (limit-len(b))/4))
		}
		if qi == 1 && len(s.sendQ)+len(s.sustainedQ) > 0 {
			// Reserve at least 25% of packet room for Bulk streams so VIP
			// bursts cannot starve Bulk traffic (Section 4.4 / 5.3).
			availRoom := limit - len(b)
			if availRoom > 4*minStreamFrame {
				qLimit = len(b) + (availRoom*3)/4
			}
		}

		for len(q) > 0 {
			st := q[0]
			if st.freed || !st.canSendNew() {
				st.queued = false
				q[0] = nil
				q = q[1:]
				continue
			}
			avail := min(st.writeOff, st.sendMax) - st.sentOff
			if opening {
				avail = min(avail, st.openEnd-st.sentOff)
			}
			n := int(min(avail, s.sendMax-s.sentNew))
			finOnly := st.finWanted && !st.finSent && st.sentOff == st.writeOff
			if n == 0 && !finOnly {
				break // the session window is exhausted
			}
			room := qLimit - len(b) - frame.StreamOverhead(st.id, st.sentOff, n)
			if room < 0 || (room == 0 && n > 0) {
				break // the queue's packet budget is full
			}
			n = min(n, room)
			off := st.sentOff
			fin := st.finWanted && !st.finSent && off+uint64(n) == st.writeOff
			b = frame.AppendStreamHeader(b, st.id, off, fin, n)
			b = st.sbuf.AppendRange(b, int(off-st.ackBase), n)
			st.sentOff += uint64(n)
			s.sentNew += uint64(n)
			p.usefulSent += uint64(n)
			if fin {
				st.finSent = true
			}
			fr = append(fr, sentFrame{kind: fkStream, sid: st.id, off: off, n: n, fin: fin})
			if st.vip && len(s.dupQ) < maxDupQueue {
				if t := s.dupTargetLocked(p.id); t != nil {
					d := dupItem{sid: st.id, off: off, n: n, fin: fin, origin: p.id, at: now}
					// Reserve bytes while both paths have send credit. A loopback
					// ACK can otherwise discard sbuf before the other writer runs.
					// Bound the extra storage per session, including split tails.
					if n > 0 && t.hasRoom() && !t.datagram && n <= minCwnd-s.dupBytes {
						d.reserved = make([]byte, n)
						copy(d.reserved, b[len(b)-n:])
						s.dupBytes += n
					}
					s.dupQ = append(s.dupQ, d)
					signal(t.wake)
				}
			}
			q[0] = nil
			q = q[1:]
			st.queued = false
			if opening && st.sentOff >= st.openEnd {
				// Payload may have arrived before the writer ran. Move it
				// behind established traffic without changing stream class.
				s.queueSendLocked(st)
			} else if st.canSendNew() { // to the back: round-robin
				st.queued = true
				switch {
				case qp == &s.sendQ && len(q)+1 >= busyQueue && st.writeOff-st.sentOff >= sustainedBacklog:
					s.sustainedQ = append(s.sustainedQ, st)
				case qp == &s.sustainedQ && st.writeOff-st.sentOff < sustainedBacklog/2:
					s.sendQ = append(s.sendQ, st)
				default:
					q = append(q, st)
				}
			}
		}
		*qp = q
	}
	return b, fr
}

// appendDupLocked sends VIP ranges again on p if p is the path chosen to
// duplicate them: the best other path, on a different peer address when
// there is one.
func (s *MPSession) appendDupLocked(p *mpPath, b []byte, fr []sentFrame, limit int, now time.Time) ([]byte, []sentFrame) {
	if len(s.dupQ) == 0 {
		return b, fr
	}
	kept := s.dupQ[:0]
	for _, d := range s.dupQ {
		st := s.streams[d.sid]
		if st == nil || st.sendAborted() || now.Sub(d.at) > dupMaxAge {
			continue
		}
		end := d.off + uint64(d.n)
		off, n := max(d.off, st.ackBase), 0
		switch {
		case len(d.reserved) > 0:
			off, n = d.off, d.n
		case off < end:
			n = int(end - off)
		default:
			off = end
		}
		if n == 0 && (!d.fin || st.finAcked) {
			continue // already acknowledged
		}
		target := s.dupTargetLocked(d.origin)
		if target == nil {
			continue
		}
		room := limit - len(b) - frame.StreamOverhead(st.id, off, n)
		if target != p || room < 0 || (room == 0 && n > 0) {
			kept = append(kept, d)
			continue
		}
		// A piggybacked ACK or smaller path MTU can leave less room
		// than on the origin. Preserve the tail instead of starving it.
		if n > room {
			tail := d
			tail.off, tail.n = off+uint64(room), n-room
			// Keep charging the full allocation until the last fragment.
			kept = append(kept, tail)
			n, d.fin = room, false
		}
		b = frame.AppendStreamHeader(b, st.id, off, d.fin, n)
		if len(d.reserved) > 0 {
			start := len(d.reserved) - d.n
			b = append(b, d.reserved[start:start+n]...)
		} else {
			b = st.sbuf.AppendRange(b, int(off-st.ackBase), n)
		}
		fr = append(fr, sentFrame{kind: fkStream, sid: st.id, off: off, n: n, fin: d.fin})
	}
	clear(s.dupQ[len(kept):])
	s.dupQ = kept
	s.dupBytes = 0
	for _, queued := range kept {
		s.dupBytes += len(queued.reserved)
	}
	return b, fr
}

// dupTargetLocked picks the path that duplicates what origin sent.
func (s *MPSession) dupTargetLocked(origin uint64) *mpPath {
	o := s.paths[origin]
	var fallback *mpPath
	for _, q := range s.order {
		if q.id == origin || !q.healthy() {
			continue
		}
		if o == nil || hostOf(q.meta.Remote) != hostOf(o.meta.Remote) {
			return q
		}
		if fallback == nil {
			fallback = q
		}
	}
	return fallback
}

// hostOf strips the port from a "host:port" remote; other forms (a relayed
// path's "via id") are returned whole.
func hostOf(remote string) string {
	if h, _, err := net.SplitHostPort(remote); err == nil {
		return h
	}
	return remote
}
