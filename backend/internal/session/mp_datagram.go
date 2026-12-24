package session

import (
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"

	"marmot/internal/crypto"
	"marmot/internal/frame"
)

// Datagrams of UDP flows (ADR-0019): when both sides keep CapDatagrams, a
// flow's payloads travel in DATAGRAM frames that are never resent. A
// payload too large for one packet goes on the stream, framed as in spec
// §6.1, so the receiver reads from both.

const (
	maxDgQueue    = 8192    // datagrams waiting to be sent, per session
	maxDgQueueLen = 1 << 20 // and their bytes
	dgRecvQueue   = 256     // datagrams waiting to be read, per stream
)

// DatagramStream is implemented by streams and accounting wrappers that carry
// unreliable UDP datagrams natively (falling back to framed stream transport
// only when the session lacks CapDatagrams or a payload exceeds path budget).
type DatagramStream interface {
	WriteDatagram(scratch, payload []byte) error
	ReadDatagram(buf []byte) (int, error)
}

// WriteDatagram sends one UDP payload on st: unreliably when the session
// allows it and the payload fits one packet, framed on the stream
// otherwise. scratch must hold 2+len(payload) bytes.
func WriteDatagram(st io.Writer, scratch, payload []byte) error {
	if ds, ok := st.(DatagramStream); ok {
		return ds.WriteDatagram(scratch, payload)
	}
	if ds, ok := st.(datagramStream); ok {
		return ds.writeDatagram(scratch, payload)
	}
	return frame.WriteDatagram(st, scratch, payload)
}

// ReadDatagram reads the next UDP payload of st, whichever way it came.
// buf must hold frame.MaxDatagram bytes.
func ReadDatagram(st io.Reader, buf []byte) (int, error) {
	if ds, ok := st.(DatagramStream); ok {
		return ds.ReadDatagram(buf)
	}
	if ds, ok := st.(datagramStream); ok {
		return ds.readDatagram(buf)
	}
	return frame.ReadDatagram(st, buf)
}

// datagramSource hands out received datagrams without a caller buffer.
type datagramSource interface {
	NextDatagram() ([]byte, error)
}

// NextDatagram returns the next UDP payload of st, whichever way it came.
// The caller owns it. A waiting flow holds no buffer: a node has tens of
// thousands of them, and each may receive up to frame.MaxDatagram bytes.
func NextDatagram(st io.Reader) ([]byte, error) {
	if ds, ok := st.(datagramSource); ok {
		return ds.NextDatagram()
	}
	if _, ok := st.(DatagramStream); ok {
		buf := make([]byte, frame.MaxDatagram)
		n, err := ReadDatagram(st, buf)
		return buf[:n], err
	}
	return frame.ReadOwnedDatagram(st)
}

// datagramStream is a stream that can carry unreliable datagrams.
type datagramStream interface {
	writeDatagram(scratch, payload []byte) error
	readDatagram(buf []byte) (int, error)
}

// dgItem is a datagram waiting to be sent.
type dgItem struct {
	sid  uint32
	data []byte
}

// dgQ's length is the number of live items. Its backing array wraps at
// capacity. Only the producer and lane writer touch it, under the queue lock.
func (s *MPSession) dgAt(i int) *dgItem {
	i += s.dgHead
	if i >= cap(s.dgQ) {
		i -= cap(s.dgQ)
	}
	return &s.dgQ[:cap(s.dgQ)][i]
}

func (s *MPSession) dgPush(it dgItem) {
	n := len(s.dgQ)
	if n == cap(s.dgQ) {
		next := make([]dgItem, n, min(maxDgQueue, max(32, n*2)))
		k := copy(next, s.dgQ[s.dgHead:])
		copy(next[k:], s.dgQ[:s.dgHead])
		s.dgQ, s.dgHead = next, 0
	}
	s.dgQ = s.dgQ[:n+1]
	*s.dgAt(n) = it
}

func (s *MPSession) dgAdvance(n int) {
	for i := range n {
		*s.dgAt(i) = dgItem{}
	}
	s.dgHead += n
	if s.dgHead >= cap(s.dgQ) {
		s.dgHead -= cap(s.dgQ)
	}
	s.dgQ = s.dgQ[:len(s.dgQ)-n]
}

// dgState is a v2 stream's datagram side.
type dgState struct {
	sealed   atomic.Bool
	initOnce sync.Once
	in       chan []byte
	pumpOnce sync.Once
	pumpErr  error
	pumpDone chan struct{}
}

// A TCP stream never needs a 256-entry datagram queue. The receive
// path can deliver a datagram before the first application read.
func (d *dgState) init() {
	d.initOnce.Do(func() {
		d.in = make(chan []byte, dgRecvQueue)
		d.pumpDone = make(chan struct{})
	})
}

func (s *MPSession) datagramsOK() bool { return s.caps&crypto.CapDatagrams != 0 }

// dgBudgetLocked is the largest payload that fits one packet on every
// path that could carry it.
func (s *MPSession) dgBudgetLocked() int {
	budget := 0
	for _, p := range s.order {
		if !p.healthy() {
			continue
		}
		room := p.maxBody - 8 - frame.DatagramFrameOverhead
		if p.datagram {
			room = p.maxBody - fecReserve - frame.DatagramFrameOverhead
		}
		if budget == 0 || room < budget {
			budget = room
		}
	}
	return budget
}

func (st *mpStream) writeDatagram(scratch, payload []byte) error {
	s := st.s
	// A positive budget is published only for negotiated DATAGRAMs.
	// Lane changes invalidate it under mu. A sealed stream always takes
	// the slow path for the exact close/reset error.
	s.dgMu.Lock()
	budget := int(s.dgBudget.Load())
	if budget <= 0 || len(payload) > budget || st.dg.sealed.Load() {
		s.dgMu.Unlock()
		s.mu.Lock()
		if err := st.writeErrLocked(); err != nil {
			s.mu.Unlock()
			return err
		}
		budget = s.dgBudgetLocked()
		if !s.datagramsOK() || budget <= 0 || len(payload) > budget {
			s.mu.Unlock()
			return frame.WriteDatagram(st, scratch, payload)
		}
		s.dgBudget.Store(int32(budget))
		s.dgMu.Lock()
		s.mu.Unlock()
	}
	for len(s.dgQ) >= maxDgQueue || (s.dgBytes+len(payload) > maxDgQueueLen && len(s.dgQ) > 0) {
		s.dgEvicted.Add(1)
		s.dgBytes -= len(s.dgAt(0).data) // the oldest is the least useful
		s.dgAdvance(1)
	}
	s.dgPush(dgItem{sid: st.id, data: append([]byte(nil), payload...)})
	s.dgBytes += len(payload)
	notify := !s.dgNotified
	if notify {
		s.dgPending.Store(true)
		s.dgNotified = true
	}
	s.dgMu.Unlock()
	if notify {
		s.wakeWriters()
	}
	return nil
}

func (st *mpStream) readDatagram(buf []byte) (int, error) {
	if !st.s.datagramsOK() {
		return frame.ReadDatagram(st, buf)
	}
	d, err := st.NextDatagram()
	return copy(buf, d), err
}

// NextDatagram implements datagramSource.
func (st *mpStream) NextDatagram() ([]byte, error) {
	if !st.s.datagramsOK() {
		return frame.ReadOwnedDatagram(st)
	}
	st.dg.init()
	st.dg.pumpOnce.Do(func() { go st.pumpStreamDatagrams() })
	select {
	case d := <-st.dg.in:
		return d, nil
	default:
	}
	select {
	case d := <-st.dg.in:
		return d, nil
	case <-st.dg.pumpDone:
		select {
		case d := <-st.dg.in: // drain what arrived before the end
			return d, nil
		default:
		}
		return nil, st.dg.pumpErr
	case <-st.rdl.wait():
		return nil, os.ErrDeadlineExceeded
	}
}

// pumpStreamDatagrams moves datagrams framed on the stream (too large for
// a packet) into the same queue as DATAGRAM frames; the stream's end ends
// the flow.
func (st *mpStream) pumpStreamDatagrams() {
	defer close(st.dg.pumpDone)
	for {
		payload, err := frame.ReadOwnedDatagram(st)
		if err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) {
				err = io.EOF
			}
			st.dg.pumpErr = err
			return
		}
		select {
		case st.dg.in <- payload:
		case <-st.s.done:
			st.dg.pumpErr = io.EOF
			return
		}
	}
}

// onDatagramLocked queues a received DATAGRAM frame for its stream; with
// no room it is dropped, as the network would.
func (s *MPSession) onDatagramLocked(f *frame.Frame) {
	st := s.streams[f.StreamID]
	if st == nil || st.readClosed || st.resetIn {
		return
	}
	st.dg.init()
	select {
	case st.dg.in <- append([]byte(nil), f.Data...):
		s.dgRecv++
		s.dgBytesRecv += uint64(len(f.Data))
	default:
		s.dgRejected++
	}
}

// appendDatagramsLocked appends queued datagrams that fit; they are never
// resent, so their frames are recorded only to count in flight.
func (s *MPSession) appendDatagramsLocked(b []byte, fr []sentFrame, limit int) ([]byte, []sentFrame) {
	s.dgMu.Lock()
	defer s.dgMu.Unlock()
	// Re-arm on every inspection, even if only unconfirmed flows were
	// seen. A later eligible packet must be able to wake a sleeping lane.
	s.dgNotified = false
	// Reserve stream capacity after the first eligible datagram. Even a
	// maximum-size datagram must be able to progress under constant TCP load.
	softLimit := limit
	if len(s.openQ)+len(s.sendQ)+len(s.sustainedQ)+len(s.vipQ) > 0 {
		softLimit -= max(0, limit-len(b)) / 4
	}
	sent := false
	scanned := 0
	kept := s.dgDeferred[:0]

	for i := 0; i < len(s.dgQ); i++ {
		it := *s.dgAt(i)
		if sent && limit-len(b) < frame.DatagramFrameOverhead+len(it.data) {
			break
		}
		scanned++
		st := s.streams[it.sid]
		if st == nil || st.sendAborted() {
			s.dgBytes -= len(it.data)
			continue
		}
		// A second lane can overtake the opening STREAM frame. Wait for
		// proof the peer knows a locally opened stream before sending
		// unrecoverable data. Remote openers already know the stream.
		if st.sentOff == 0 || (st.local && st.ackBase == 0) || limit-len(b) < frame.DatagramFrameOverhead+len(it.data) {
			kept = append(kept, it)
			continue
		}
		b = frame.AppendDatagram(b, it.sid, it.data)
		if !sent {
			// Datagram frames elicit an ACK but need no individual retransmit state.
			fr = append(fr, sentFrame{kind: fkDatagram})
			sent = true
			limit = softLimit
		}
		s.dgBytes -= len(it.data)
		s.dgSent++
		s.dgBytesSent += uint64(len(it.data))
	}
	s.dgAdvance(scanned - len(kept))
	for i, it := range kept {
		*s.dgAt(i) = it
	}
	clear(kept)
	s.dgDeferred = kept[:0]
	s.dgPending.Store(len(s.dgQ) > 0)
	return b, fr
}

// WriteDatagram implements DatagramStream for mpStream.
func (st *mpStream) WriteDatagram(scratch, payload []byte) error {
	return st.writeDatagram(scratch, payload)
}

// ReadDatagram implements DatagramStream for mpStream.
func (st *mpStream) ReadDatagram(buf []byte) (int, error) {
	return st.readDatagram(buf)
}

// WriteDatagram implements DatagramStream for openedStream.
func (s *openedStream) WriteDatagram(scratch, payload []byte) error {
	return s.writeDatagram(scratch, payload)
}

// ReadDatagram implements DatagramStream for openedStream.
func (s *openedStream) ReadDatagram(buf []byte) (int, error) {
	return s.readDatagram(buf)
}

// The opener's wrapper reads the reply byte first, then passes on.
func (s *openedStream) writeDatagram(scratch, payload []byte) error {
	if ds, ok := s.st.(datagramStream); ok {
		return ds.writeDatagram(scratch, payload)
	}
	return frame.WriteDatagram(s.st, scratch, payload)
}

// NextDatagram implements datagramSource.
func (s *openedStream) NextDatagram() ([]byte, error) {
	if err := s.readReply(); err != nil {
		return nil, err
	}
	return NextDatagram(s.st)
}

func (s *openedStream) readDatagram(buf []byte) (int, error) {
	if err := s.readReply(); err != nil {
		return 0, err
	}
	if ds, ok := s.st.(datagramStream); ok {
		return ds.readDatagram(buf)
	}
	return frame.ReadDatagram(s.st, buf)
}
