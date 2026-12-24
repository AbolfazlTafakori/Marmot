package steering

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/session"
	"marmot/internal/socketbuf"
	"marmot/internal/udpio"
)

// flowQueue is how many datagrams may wait for a slow stream; beyond it
// datagrams are dropped, as a congested router would.
const flowQueue = 128

const (
	// maxUDPFlows bounds the flows of one port, so that packets with forged
	// source addresses cannot exhaust the node's memory.
	maxUDPFlows = 65536
	// A new flow on a full port replaces an idle one: the most idle of a
	// few picked at random, if silent for at least evictIdle.
	evictSample = 16
	evictIdle   = 5 * time.Second
)

// udpPort demultiplexes one UDP socket into flows keyed by client address;
// each flow is one stream.
type udpPort struct {
	p    *port
	conn *net.UDPConn

	limit int // most flows at once

	mu    sync.Mutex
	flows map[netip.AddrPort]*udpFlow

	dropped atomic.Uint64 // datagrams over the port's rate or flow limit
}

type udpFlow struct {
	u      *udpPort
	client netip.AddrPort
	queue  chan *[]byte
	done   chan struct{}
	last   atomic.Int64

	once sync.Once
	mu   sync.Mutex
	st   session.Stream
}

func newUDPPort(p *port, c *net.UDPConn) *udpPort {
	socketbuf.TuneFanIn(c)
	return &udpPort{p: p, conn: c, limit: maxUDPFlows, flows: make(map[netip.AddrPort]*udpFlow)}
}

func (u *udpPort) readLoop() {
	defer u.p.wg.Done()
	r, err := udpio.NewReader(u.conn, false)
	if err != nil {
		return
	}
	for {
		pkts, err := r.Read()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue // e.g. ICMP port unreachable reported on Windows
		}
		for i := range pkts {
			u.receive(pkts[i].Data, pkts[i].From)
		}
		if u.p.ctx.Err() != nil {
			return
		}
	}
}

// receive queues one datagram on its flow. It never waits: every client of
// the port shares this goroutine.
func (u *udpPort) receive(data []byte, from netip.AddrPort) {
	n := len(data)
	f := u.flow(from)
	if f == nil {
		u.dropped.Add(1)
		return
	}
	if !u.p.limiter.Load().Allow(n) {
		u.dropped.Add(1)
		return
	}
	if !u.p.quota.ChargeExact(uint64(n)) {
		return
	}
	u.p.bytesIn.Add(int64(n))
	pkt := core.GetBuf(n)
	copy(*pkt, data)
	select {
	case f.queue <- pkt:
	default:
		core.PutBuf(pkt)
	}
}

// flow returns the flow for client, starting one if needed. It returns nil
// when admission is closed or the port is full of active flows.
func (u *udpPort) flow(client netip.AddrPort) *udpFlow {
	u.mu.Lock()
	defer u.mu.Unlock()
	if f := u.flows[client]; f != nil {
		return f
	}
	if u.p.ctx.Err() != nil || u.p.retired.Load() || u.p.overQuota() {
		return nil
	}
	if len(u.flows) >= u.limit {
		victim := u.idlestLocked()
		if victim == nil {
			return nil
		}
		delete(u.flows, victim.client)
		go victim.close() // closing a stream may block
	}
	if !u.p.s.clients.acquire(client.Addr()) {
		return nil
	}
	f := &udpFlow{u: u, client: client, queue: make(chan *[]byte, flowQueue), done: make(chan struct{})}
	f.touch()
	u.flows[client] = f
	u.p.wg.Add(1)
	go f.run()
	return f
}

// idlestLocked samples a few flows (map order is random) and returns the
// one silent for longest, or nil if all are in use.
func (u *udpPort) idlestLocked() *udpFlow {
	var victim *udpFlow
	oldest := time.Now().Add(-evictIdle).UnixNano()
	seen := 0
	for _, f := range u.flows {
		if last := f.last.Load(); last < oldest {
			victim, oldest = f, last
		}
		if seen++; seen == evictSample {
			break
		}
	}
	return victim
}

func (u *udpPort) remove(f *udpFlow) {
	u.mu.Lock()
	if u.flows[f.client] == f {
		delete(u.flows, f.client)
	}
	u.mu.Unlock()
}

func (u *udpPort) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.flows)
}

// janitor ends flows that have been idle for the configured timeout.
func (u *udpPort) janitor() {
	defer u.p.wg.Done()
	idle := u.p.s.cfg.UDPIdleTimeout
	t := time.NewTicker(idle / 4)
	defer t.Stop()
	for {
		select {
		case <-u.p.ctx.Done():
			return
		case <-t.C:
		}
		u.mu.Lock()
		var stale []*udpFlow
		for _, f := range u.flows {
			if time.Since(time.Unix(0, f.last.Load())) > idle {
				stale = append(stale, f)
			}
		}
		u.mu.Unlock()
		for _, f := range stale {
			f.close()
		}
	}
}

// resetFlows closes all active UDP flows without closing the underlying UDP
// socket, used when a port's tunnel owner or destination changes on reload.
func (u *udpPort) resetFlows() {
	u.mu.Lock()
	all := make([]*udpFlow, 0, len(u.flows))
	for _, f := range u.flows {
		all = append(all, f)
	}
	u.mu.Unlock()
	for _, f := range all {
		f.close()
	}
}

func (u *udpPort) close() {
	_ = u.conn.Close()
	u.mu.Lock()
	all := make([]*udpFlow, 0, len(u.flows))
	for _, f := range u.flows {
		all = append(all, f)
	}
	u.mu.Unlock()
	for _, f := range all {
		f.close()
	}
}

func (f *udpFlow) touch() { f.last.Store(time.Now().UnixNano()) }

func (f *udpFlow) close() {
	f.once.Do(func() {
		close(f.done)
		f.mu.Lock()
		if f.st != nil {
			_ = f.st.Close()
		}
		f.mu.Unlock()
		f.u.remove(f)
		f.u.p.s.clients.release(f.client.Addr())
	})
}

// run opens the flow's stream and pumps datagrams both ways.
func (f *udpFlow) run() {
	defer f.u.p.wg.Done()
	defer f.drain()
	defer f.close()
	r := f.u.p.rule()
	h := frame.StreamHeader{Proto: core.ProtoUDP, Class: r.Class, TargetPort: r.TargetPort, Client: f.client}
	ctx, cancel := context.WithTimeout(f.u.p.ctx, openTimeout)
	st, err := f.u.p.s.cfg.Opener.Open(ctx, r, h)
	cancel()
	if err != nil {
		f.u.p.s.log.Debug("no stream for udp flow", "port", r.Port, "err", err)
		return
	}
	f.mu.Lock()
	f.st = st
	f.mu.Unlock()
	select {
	case <-f.done: // closed while opening
		_ = st.Close()
		return
	default:
	}

	f.u.p.wg.Add(1)
	go f.downlink(st)
	scratch := make([]byte, 2+core.SmallBufSize)
	for {
		select {
		case <-f.done:
			return
		case pkt := <-f.queue:
			if need := 2 + len(*pkt); need > len(scratch) {
				scratch = make([]byte, need)
			}
			err := session.WriteDatagram(st, scratch, *pkt)
			core.PutBuf(pkt)
			if err != nil {
				return
			}
			f.touch()
		}
	}
}

func (f *udpFlow) downlink(st session.Stream) {
	defer f.u.p.wg.Done()
	defer f.close()
	for {
		d, err := session.NextDatagram(st)
		if err != nil {
			return
		}
		n := len(d)
		f.touch()
		lease, ok := f.u.p.quota.Reserve(uint64(n))
		if !ok {
			return
		}
		if f.u.p.waitRate(f.u.p.ctx, n) != nil {
			lease.Release()
			return
		}
		f.u.p.bytesOut.Add(int64(n))
		if _, err := f.u.conn.WriteToUDPAddrPort(d, f.client); err != nil {
			f.u.p.bytesOut.Add(-int64(n))
			lease.Release()
			return
		}
		lease.Commit(uint64(n))
	}
}

// drain returns queued buffers to the pool after the flow ends.
func (f *udpFlow) drain() {
	for {
		select {
		case pkt := <-f.queue:
			core.PutBuf(pkt)
		default:
			return
		}
	}
}
