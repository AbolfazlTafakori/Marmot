package steering

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"

	"marmot/internal/core"
	"marmot/internal/frame"
)

// tcpListener is what a port needs of its *net.TCPListener; tests stand in
// one that fails.
type tcpListener interface {
	AcceptTCP() (*net.TCPConn, error)
	Close() error
}

// port is one bound user-facing port (TCP and/or UDP).
type port struct {
	retired atomic.Bool
	sealed  bool // guarded by Steering.mu
	s       *Steering
	r       atomic.Pointer[Rule]
	quota   *core.QuotaCounter
	limiter atomic.Pointer[core.RateLimiter]
	tcp     tcpListener
	udp     *udpPort
	ctx     context.Context
	cancel  context.CancelFunc

	mu    sync.Mutex
	conns map[net.Conn]struct{}
	wg    sync.WaitGroup

	// Bytes from users into the tunnel and back, counted as they flow.
	bytesIn  atomic.Int64
	bytesOut atomic.Int64
}

// listen binds r's protocols on all addresses (dual stack).
func listen(s *Steering, r Rule) (*port, error) {
	ctx, cancel := context.WithCancel(context.Background())
	q := r.QuotaCounter
	if q == nil {
		q = core.NewQuotaCounter(r.QuotaBytes)
	}
	p := &port{s: s, quota: q, ctx: ctx, cancel: cancel, conns: make(map[net.Conn]struct{})}
	p.setRule(r)
	var bindIP net.IP
	if r.Bind != "" {
		bindIP = net.ParseIP(r.Bind)
	}
	if r.has(core.ProtoTCP) {
		l, err := net.ListenTCP("tcp", &net.TCPAddr{IP: bindIP, Port: int(r.Port)})
		if err != nil {
			cancel()
			return nil, err
		}
		p.tcp = l
	}
	if r.has(core.ProtoUDP) {
		c, err := net.ListenUDP("udp", &net.UDPAddr{IP: bindIP, Port: int(r.Port)})
		if err != nil {
			if p.tcp != nil {
				_ = p.tcp.Close()
			}
			cancel()
			return nil, err
		}
		p.udp = newUDPPort(p, c)
	}
	return p, nil
}

// start admits traffic only after every socket in a batch is bound.
func (p *port) start() {
	if p.tcp != nil {
		p.wg.Add(1)
		go p.acceptLoop()
	}
	if p.udp != nil {
		p.wg.Add(2)
		go p.udp.readLoop()
		go p.udp.janitor()
	}
}

func (p *port) rule() Rule { return *p.r.Load() }

func (p *port) setRule(r Rule) {
	p.r.Store(&r)
	if p.quota != nil {
		p.quota.SetLimit(r.QuotaBytes)
	}
	cur := p.limiter.Load()
	switch {
	case r.RateBps <= 0:
		p.limiter.Store(nil)
	case cur == nil:
		p.limiter.Store(core.NewRateLimiter(r.RateBps))
	default:
		cur.SetRate(r.RateBps)
	}
}

func (p *port) overQuota() bool {
	return p.quota != nil && p.quota.Exceeded()
}

func (p *port) waitRate(ctx context.Context, n int) error {
	if lim := p.limiter.Load(); lim != nil {
		return lim.Wait(ctx, n)
	}
	return nil
}

func (p *port) acceptLoop() {
	defer p.wg.Done()
	var retry core.AcceptBackoff
	for {
		c, err := p.tcp.AcceptTCP()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			p.s.log.Warn("accept failed", "port", p.rule().Port, "err", err)
			if !retry.Wait(p.ctx) {
				return
			}
			continue
		}
		retry.Reset()
		if p.retired.Load() {
			_ = c.Close()
			continue
		}
		if !p.track(c) {
			_ = c.Close()
			return
		}
		p.wg.Add(1)
		go p.handleTCP(c)
	}
}

func (p *port) handleTCP(c *net.TCPConn) {
	defer p.wg.Done()
	defer p.untrack(c)
	r := p.rule()
	if p.overQuota() {
		p.s.log.Debug("port quota exceeded; refusing connection", "port", r.Port)
		_ = c.Close()
		return
	}
	client, err := netip.ParseAddrPort(c.RemoteAddr().String())
	if err != nil {
		_ = c.Close()
		return
	}
	if !p.s.clients.acquire(client.Addr()) {
		p.s.log.Debug("too many connections from one address", "port", r.Port)
		_ = c.Close()
		return
	}
	defer p.s.clients.release(client.Addr())
	h := frame.StreamHeader{Proto: core.ProtoTCP, Class: r.Class, TargetPort: r.TargetPort, Client: client}
	ctx, cancel := context.WithTimeout(p.ctx, openTimeout)
	cc := &countedConn{Conn: c, p: p, ctx: ctx, in: &p.bytesIn, out: &p.bytesOut}
	st, err := OpenTCP(ctx, p.s.cfg.Opener, r, h, c, cc.chargeRead)
	cancel()
	if err != nil {
		p.s.log.Debug("no stream for connection", "port", r.Port, "err", err)
		_ = c.Close()
		return
	}
	connCtx, connCancel := context.WithCancel(p.ctx)
	cc.ctx, cc.cancel = connCtx, connCancel
	core.Pipe(cc, st)
	connCancel()
}

// countedConn counts a user connection's bytes as they pass, enforces atomic
// port quota and token-bucket rate limits, wakes blocked waits on Close, and
// forwards TCP half-close (CloseWrite).
type countedConn struct {
	net.Conn
	p       *port
	ctx     context.Context
	cancel  context.CancelFunc
	in, out *atomic.Int64
	idle    *core.IdleConn // set by the first ReadBuf
}

func (c *countedConn) Close() error {
	if c.cancel != nil {
		c.cancel()
	}
	return c.Conn.Close()
}

func (c *countedConn) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	limit, err := c.allowRead(len(b))
	if err != nil {
		return 0, err
	}
	n, err := c.Conn.Read(b[:limit])
	if n > 0 {
		if err := c.chargeRead(n); err != nil {
			return 0, err
		}
		if c.p.overQuota() {
			_ = c.Close()
			return n, net.ErrClosed
		}
	}
	return n, err
}

// ReadBuf implements core.BufReader.
func (c *countedConn) ReadBuf(limit int) (*[]byte, error) {
	if c.idle == nil {
		if c.idle = core.NewIdleConn(c.Conn); c.idle == nil {
			bp := core.GetBuf(limit)
			n, err := c.Read(*bp)
			if n == 0 {
				core.PutBuf(bp)
				return nil, err
			}
			*bp = (*bp)[:n]
			return bp, err
		}
	}
	limit, err := c.allowRead(limit)
	if err != nil {
		return nil, err
	}
	bp, err := c.idle.ReadBuf(limit)
	if bp == nil {
		return nil, err
	}
	if err := c.chargeRead(len(*bp)); err != nil {
		core.PutBuf(bp)
		return nil, err
	}
	if c.p.overQuota() {
		_ = c.Close()
		return bp, net.ErrClosed
	}
	return bp, err
}

// allowRead lowers n to what the port's quota still allows.
func (c *countedConn) allowRead(n int) (int, error) {
	rem, limited := c.p.quota.Remaining()
	if c.p.overQuota() || (limited && rem == 0) {
		_ = c.Close()
		return 0, net.ErrClosed
	}
	if limited && rem < uint64(n) {
		n = int(rem)
	}
	return n, nil
}

func (c *countedConn) chargeRead(n int) error {
	// Multiple readers can observe the same remaining credit before
	// their blocking reads. Admit the actual payload atomically before
	// handing any bytes to the forwarding loop.
	if !c.p.quota.ChargeExact(uint64(n)) {
		_ = c.Close()
		return net.ErrClosed
	}
	c.in.Add(int64(n))
	if werr := c.p.waitRate(c.ctx, n); werr != nil {
		_ = c.Close()
		return werr
	}
	return nil
}

func (c *countedConn) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	lease, ok := c.p.quota.Reserve(uint64(len(b)))
	if !ok {
		_ = c.Close()
		return 0, net.ErrClosed
	}
	if werr := c.p.waitRate(c.ctx, len(b)); werr != nil {
		lease.Release()
		_ = c.Close()
		return 0, werr
	}
	n, err := c.Conn.Write(b)
	lease.Commit(uint64(max(n, 0)))
	c.out.Add(int64(n))
	return n, err
}

// CloseWrite forwards TCP half-close through the accounting wrapper.
func (c *countedConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return core.ErrHalfCloseUnsupported
}

// track registers c so close can end it; it fails once the port closes.
func (p *port) track(c net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil {
		return false
	}
	p.conns[c] = struct{}{}
	return true
}

func (p *port) untrack(c net.Conn) {
	p.mu.Lock()
	delete(p.conns, c)
	p.mu.Unlock()
}

func (p *port) active() (tcp, udp int) {
	p.mu.Lock()
	tcp = len(p.conns)
	p.mu.Unlock()
	if p.udp != nil {
		udp = p.udp.count()
	}
	return tcp, udp
}

// close unbinds the port, ends its connections and flows, and waits.
func (p *port) close() {
	p.cancel()
	if p.tcp != nil {
		_ = p.tcp.Close()
	}
	if p.udp != nil {
		p.udp.close()
	}
	p.mu.Lock()
	for c := range p.conns {
		_ = c.Close()
	}
	p.mu.Unlock()
	p.wg.Wait()
}
