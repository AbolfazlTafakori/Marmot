package rawip

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/net/bpf"
)

const (
	synRetry      = 500 * time.Millisecond
	flowIdle      = 2 * time.Minute
	halfOpenIdle  = 10 * time.Second
	maxFlows      = 4096
	sweepInterval = 10 * time.Second
	desyncTTLMax  = 20 // a data segment at or below this TTL is a desync decoy
)

var errNoFlow = errors.New("rawip: no such flow")

// flow is the TCP state shown on the wire for one peer: numbers that move as
// a real connection's would, which stateful firewalls on the way check.
type flow struct {
	mu            sync.Mutex
	out           *sender
	local, remote netip.AddrPort
	seq, ack      uint32
	tsRecent      uint32
	tsBase        uint32
	used          time.Time
	confirmed     bool // the peer answered our SYN-ACK
	preludeDone   bool // the decoy ClientHello has been stripped
	preludeBuf    []byte
}

func newFlow(s *rawSocket, local, remote netip.AddrPort) *flow {
	return &flow{out: s.sender(local.Addr(), remote.Addr()), local: local, remote: remote,
		seq: rand.Uint32(), tsBase: rand.Uint32(), used: time.Now()} //nolint:gosec // cover values, not secrets
}

func (f *flow) appendLocked(b []byte, flags byte, seq uint32, payload []byte) []byte {
	ts := f.tsBase + uint32(time.Now().UnixMilli())
	return appendSegment(b, segment{src: f.local.Port(), dst: f.remote.Port(), seq: seq, ack: f.ack, flags: flags, tsVal: ts, payload: payload},
		f.tsRecent, f.local.Addr(), f.remote.Addr())
}

// control sends one segment without data.
func (f *flow) control(flags byte, seq uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.out.add(f.appendLocked(f.out.buffer(), flags, seq, nil)); err != nil {
		return err
	}
	return f.out.flush()
}

// sendRaw sends payload in one segment without the length prefix, for the
// decoy ClientHello that precedes the framed stream.
func (f *flow) sendRaw(payload []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.out.add(f.appendLocked(f.out.buffer(), flagPSH|flagACK, f.seq, payload)); err != nil {
		return err
	}
	f.seq += uint32(len(payload))
	return f.out.flush()
}

// desyncProbe injects one decoy data segment at the current sequence with a low
// IP TTL, so a nearby DPI box reassembles its random bytes while the segment
// expires before the real server. The sequence does not advance: the real
// payload reuses it, so the server's stream stays clean and the middlebox is
// left holding content that never classifies (active TTL desync, ADR-0025).
func (f *flow) desyncProbe(ttl int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.local.Addr().Is6() {
		return nil // TTL desync is an IPv4 technique; v6 lanes skip it
	}
	decoy := make([]byte, 24+rand.IntN(40)) //nolint:gosec // cover bytes, not secrets
	for i := range decoy {
		decoy[i] = byte(rand.Uint32()) //nolint:gosec // cover bytes, not secrets
	}
	seg := f.appendLocked(f.out.buffer(), flagPSH|flagACK, f.seq, decoy)
	return f.out.sendTTL(seg, ttl)
}

// send carries each packet in one segment. The length in front lets the
// receiver split segments its kernel has joined.
func (f *flow) send(pkts [][]byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body [2048]byte
	for _, p := range pkts {
		if len(p)+lengthPrefix > len(body) {
			return errors.New("rawip: packet too large")
		}
		binary.BigEndian.PutUint16(body[:], uint16(len(p)))
		n := lengthPrefix + copy(body[lengthPrefix:], p)
		if err := f.out.add(f.appendLocked(f.out.buffer(), flagPSH|flagACK, f.seq, body[:n])); err != nil {
			return err
		}
		f.seq += uint32(n)
	}
	return f.out.flush()
}

// received advances the numbers we acknowledge. Loss is never shown: the
// session above recovers it.
func (f *flow) received(s *segment) {
	f.mu.Lock()
	n := uint32(len(s.payload))
	if s.flags&(flagSYN|flagFIN) != 0 {
		n++
	}
	if end := s.seq + n; int32(end-f.ack) > 0 || s.flags&flagSYN != 0 {
		f.ack, f.tsRecent = end, s.tsVal
	}
	f.used = time.Now()
	f.mu.Unlock()
}

// frames is what is left of the last segment's payload.
type frames []byte

func (r *frames) next(b []byte) (int, bool) {
	p := *r
	if len(p) < lengthPrefix {
		return 0, false
	}
	n := int(binary.BigEndian.Uint16(p))
	if n == 0 || lengthPrefix+n > len(p) || n > len(b) {
		*r = nil
		return 0, false
	}
	copy(b, p[lengthPrefix:lengthPrefix+n])
	*r = p[lengthPrefix+n:]
	return n, true
}

// flowFilter passes the TCP segments sent to port, and from peer if nonzero.
func flowFilter(v6 bool, port, peer uint16) []bpf.Instruction {
	load := func(off uint32) bpf.Instruction { return bpf.LoadIndirect{Off: off, Size: 2} }
	prog := []bpf.Instruction{bpf.LoadConstant{Dst: bpf.RegX, Val: 0}}
	if !v6 {
		prog = []bpf.Instruction{bpf.LoadMemShift{Off: 0}} // X = IPv4 header length
	}
	prog = append(prog, load(2), bpf.JumpIf{Cond: bpf.JumpEqual, Val: uint32(port), SkipTrue: 1}, bpf.RetConstant{Val: 0})
	if peer != 0 {
		prog = append(prog, load(0), bpf.JumpIf{Cond: bpf.JumpEqual, Val: uint32(peer), SkipTrue: 1}, bpf.RetConstant{Val: 0})
	}
	return append(prog, bpf.RetConstant{Val: maxPacket})
}

// dialedFlow is the client end: one flow on its own socket.
type dialedFlow struct {
	s     *rawSocket
	f     *flow
	guard net.Listener
	rest  frames
	once  sync.Once
}

func dialFlow(ctx context.Context, remote netip.AddrPort, src netip.Addr, hello []byte, desyncTTL int) (*dialedFlow, error) {
	guard, err := guardPort(ctx, "tcp", netip.AddrPortFrom(src, 0).String())
	if err != nil {
		return nil, err
	}
	local := netip.AddrPortFrom(src, uint16(guard.Addr().(*net.TCPAddr).Port))
	s, err := openRaw(ctx, "tcp", src.Is6(), src, flowFilter(src.Is6(), local.Port(), remote.Port()))
	if err != nil {
		_ = guard.Close()
		return nil, err
	}
	d := &dialedFlow{s: s, f: newFlow(s, local, remote), guard: guard}
	if err := d.connect(ctx); err != nil {
		_ = d.Close()
		return nil, err
	}
	if desyncTTL > 0 {
		if err := d.f.desyncProbe(desyncTTL); err != nil {
			_ = d.Close()
			return nil, err
		}
	}
	if len(hello) > 0 {
		if err := d.f.sendRaw(hello); err != nil {
			_ = d.Close()
			return nil, err
		}
	}
	return d, nil
}

// connect opens the flow as TCP does. A RST is ignored throughout: on the
// networks this carrier is for, it is as likely injected as real.
func (d *dialedFlow) connect(ctx context.Context) error {
	stop := context.AfterFunc(ctx, func() { _ = d.s.c.SetReadDeadline(time.Unix(1, 0)) })
	defer stop()
	isn := d.f.seq
	for {
		if err := d.f.control(flagSYN, isn); err != nil {
			return err
		}
		_ = d.s.c.SetReadDeadline(time.Now().Add(synRetry))
		for ctx.Err() == nil {
			b, from, _, err := d.s.read()
			if err != nil {
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() {
					break
				}
				return err
			}
			seg, ok := parseSegment(b)
			if !ok || from != d.f.remote.Addr() || seg.flags&(flagSYN|flagACK|flagRST) != flagSYN|flagACK || seg.ack != isn+1 {
				continue
			}
			d.f.received(&seg)
			d.f.mu.Lock()
			d.f.seq = isn + 1
			d.f.mu.Unlock()
			if !stop() {
				return ctx.Err()
			}
			if err := d.s.c.SetReadDeadline(time.Time{}); err != nil {
				return err
			}
			return d.f.control(flagACK, isn+1)
		}
		if ctx.Err() != nil {
			return fmt.Errorf("faketcp dial %s: no answer: %w", d.f.remote, ctx.Err())
		}
	}
}

// ReadFromUDPAddrPort implements udp.PacketSocket.
func (d *dialedFlow) ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error) {
	for {
		if n, ok := d.rest.next(b); ok {
			return n, d.f.remote, nil
		}
		pkt, from, _, err := d.s.read()
		if err != nil {
			return 0, netip.AddrPort{}, err
		}
		seg, ok := parseSegment(pkt)
		if !ok || from != d.f.remote.Addr() || seg.flags&flagRST != 0 {
			continue
		}
		if seg.flags&flagSYN != 0 { // our ACK was lost
			_ = d.f.control(flagACK, d.nextSeq())
			continue
		}
		d.f.received(&seg)
		d.rest = seg.payload
	}
}

func (d *dialedFlow) nextSeq() uint32 {
	d.f.mu.Lock()
	defer d.f.mu.Unlock()
	return d.f.seq
}

// WriteToUDPAddrPort implements udp.PacketSocket.
func (d *dialedFlow) WriteToUDPAddrPort(b []byte, _ netip.AddrPort) (int, error) {
	return len(b), d.f.send([][]byte{b})
}

// WriteBatch implements udp.BatchSocket.
func (d *dialedFlow) WriteBatch(pkts [][]byte, _ netip.AddrPort) error { return d.f.send(pkts) }

// LocalAddr implements udp.PacketSocket.
func (d *dialedFlow) LocalAddr() net.Addr { return net.TCPAddrFromAddrPort(d.f.local) }

// Close implements udp.PacketSocket.
func (d *dialedFlow) Close() error {
	var err error
	d.once.Do(func() {
		if d.f.ack != 0 {
			_ = d.f.control(flagFIN|flagACK, d.nextSeq())
		}
		err = errors.Join(d.s.c.Close(), d.guard.Close())
	})
	return err
}

// flowTable is the server end: all flows to one port.
type flowTable struct {
	s     *rawSocket
	port  uint16
	mu    sync.RWMutex
	flows map[netip.AddrPort]*flow
	from  netip.AddrPort
	rest  frames
	swept time.Time
	decoy bool
}

func listenFlows(ctx context.Context, v6 bool, local netip.Addr, port uint16, decoy bool) (*flowTable, error) {
	s, err := openRaw(ctx, "tcp", v6, local, flowFilter(v6, port, 0))
	if err != nil {
		return nil, err
	}
	return &flowTable{s: s, port: port, flows: map[netip.AddrPort]*flow{}, swept: time.Now(), decoy: decoy}, nil
}

// ReadFromUDPAddrPort implements udp.PacketSocket.
func (t *flowTable) ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error) {
	for {
		if n, ok := t.rest.next(b); ok {
			return n, t.from, nil
		}
		pkt, src, dst, err := t.s.read()
		if err != nil {
			return 0, netip.AddrPort{}, err
		}
		t.sweep()
		seg, ok := parseSegment(pkt)
		if !ok || seg.flags&flagRST != 0 {
			continue
		}
		// A data segment that arrives with a low TTL is a desync decoy: a
		// middlebox reassembled it, but it was never meant to reach us, so it
		// never joins the stream (active TTL desync, ADR-0025).
		if len(seg.payload) > 0 && t.s.ttl > 0 && t.s.ttl <= desyncTTLMax {
			continue
		}
		from := netip.AddrPortFrom(src, seg.src)
		if seg.flags&(flagSYN|flagACK) == flagSYN {
			t.open(from, netip.AddrPortFrom(dst, t.port), &seg)
			continue
		}
		t.mu.RLock()
		f := t.flows[from]
		t.mu.RUnlock()
		if f == nil {
			continue
		}
		f.received(&seg)
		f.mu.Lock()
		f.confirmed = true
		payload := seg.payload
		if t.decoy && !f.preludeDone {
			f.preludeBuf = append(f.preludeBuf, payload...)
			rest, done, bad := stripHello(f.preludeBuf)
			switch {
			case bad:
				f.mu.Unlock()
				continue
			case !done:
				f.mu.Unlock()
				continue
			}
			f.preludeDone, f.preludeBuf, payload = true, nil, rest
		}
		f.mu.Unlock()
		t.rest, t.from = payload, from
	}
}

// open answers a SYN, or a repeated one.
func (t *flowTable) open(from, local netip.AddrPort, seg *segment) {
	t.mu.Lock()
	f := t.flows[from]
	if f != nil {
		f.mu.Lock()
		again := f.ack == seg.seq+1
		f.mu.Unlock()
		if !again {
			f = nil // the peer reused the port for a new flow
		}
	}
	if f == nil {
		if len(t.flows) >= maxFlows && t.flows[from] == nil {
			t.mu.Unlock()
			return
		}
		f = newFlow(t.s, local, from)
		f.received(seg)
		f.seq++ // our SYN takes one number
		t.flows[from] = f
	}
	t.mu.Unlock()
	f.mu.Lock()
	seq, confirmed := f.seq-1, f.confirmed
	f.mu.Unlock()
	if !confirmed {
		_ = f.control(flagSYN|flagACK, seq)
	}
}

// sweep forgets flows that went silent; only the reader calls it.
func (t *flowTable) sweep() {
	now := time.Now()
	if now.Sub(t.swept) < sweepInterval {
		return
	}
	t.swept = now
	t.mu.Lock()
	for k, f := range t.flows {
		f.mu.Lock()
		idle, confirmed := now.Sub(f.used), f.confirmed
		f.mu.Unlock()
		if idle > flowIdle || !confirmed && idle > halfOpenIdle {
			delete(t.flows, k)
		}
	}
	t.mu.Unlock()
}

// WriteToUDPAddrPort implements udp.PacketSocket.
func (t *flowTable) WriteToUDPAddrPort(b []byte, to netip.AddrPort) (int, error) {
	return len(b), t.WriteBatch([][]byte{b}, to)
}

// WriteBatch implements udp.BatchSocket.
func (t *flowTable) WriteBatch(pkts [][]byte, to netip.AddrPort) error {
	t.mu.RLock()
	f := t.flows[to]
	t.mu.RUnlock()
	if f == nil {
		return errNoFlow
	}
	return f.send(pkts)
}

// LocalAddr implements udp.PacketSocket.
func (t *flowTable) LocalAddr() net.Addr {
	a := t.s.c.LocalAddr().(*net.IPAddr)
	return &net.TCPAddr{IP: a.IP, Port: int(t.port)}
}

// Close implements udp.PacketSocket.
func (t *flowTable) Close() error { return t.s.c.Close() }
