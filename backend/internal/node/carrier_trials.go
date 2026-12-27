package node

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/doctor"
	"marmot/internal/frame"
	"marmot/internal/session"
	"marmot/internal/transport"
)

const trialHost = "trial.marmot.invalid"
const sampleSize = 256 << 10
const trialWindow = 6 * time.Minute
const maxSample = 16 << 20
const trialBytes = 64 << 20

// TrialRange limits the ports available to temporary listeners.
type TrialRange struct {
	Low  int `json:"low"`
	High int `json:"high"`
}

// Valid reports whether the trial port range is permitted.
func (r TrialRange) Valid() bool {
	return r.Low >= 1024 && r.High <= 65535 && r.High >= r.Low && r.High-r.Low < 256
}
func (r TrialRange) has(p int) bool { return r.Valid() && p >= r.Low && p <= r.High }

type trialGrant struct {
	TrialRange
	Key string
}

// ValidTrialPermissions verifies a whole persisted grant set.
func ValidTrialPermissions(raw []byte) bool {
	var grants map[string]trialGrant
	if json.Unmarshal(raw, &grants) != nil || grants == nil {
		return false
	}
	for id, g := range grants {
		if id == "" || g.Key == "" || !g.Valid() {
			return false
		}
	}
	return true
}

type trialManager struct {
	mu       sync.Mutex
	file     string
	grants   map[string]trialGrant
	running  map[string]context.CancelFunc
	progress map[string]TrialProgress
	check    func(*config.Config, int) bool
}

// TrialRequest describes a bounded test against a paired node.
type TrialRequest struct {
	TrialRange
	Carriers  []string `json:"carriers"`
	Direction string   `json:"direction"`
}

// TrialResult reports a carrier measurement and its outcome.
type TrialResult struct {
	Carrier   string  `json:"carrier"`
	Direction string  `json:"direction"`
	Status    string  `json:"status"`
	Reason    string  `json:"reason,omitempty"`
	Port      int     `json:"port"`
	RTT       float64 `json:"rttMs"`
	Jitter    float64 `json:"jitterMs"`
	Loss      float64 `json:"loss"`
	BPS       float64 `json:"bps,omitempty"`
	Score     float64 `json:"score"`
}
type trialMessage struct {
	Version int
	TrialRange
	Op, Carrier string
	Port        int
	Speed       bool
}
type trialReply struct {
	Version int
	Code    string
	Port    int
	Row     TrialResult
}

// InitTrials loads local grants and the listener conflict check.
func (n *Node) InitTrials(dir string, check func(*config.Config, int) bool) {
	m := &n.trials
	m.mu.Lock()
	defer m.mu.Unlock()
	m.file = filepath.Join(dir, "carrier-permissions.json")
	m.check = check
	m.running = map[string]context.CancelFunc{}
	m.progress = map[string]TrialProgress{}
	var grants map[string]trialGrant
	if b, e := os.ReadFile(m.file); e == nil && json.Unmarshal(b, &grants) == nil {
		m.grants = grants
	}
	if m.grants == nil {
		m.grants = map[string]trialGrant{}
	}
}
func (n *Node) trialPeer(id string) (config.Peer, bool) {
	pRows := n.Config().Peers
	for pIndex := range pRows {
		p := &pRows[pIndex]
		if p.ID == id && !config.IsPendingPublicKey(p.PublicKey) {
			return *p, true
		}
	}
	return config.Peer{}, false
}

// TrialPermission returns the current grant for a paired peer.
func (n *Node) TrialPermission(id string) (TrialRange, bool) {
	p, ok := n.trialPeer(id)
	m := &n.trials
	m.mu.Lock()
	defer m.mu.Unlock()
	g := m.grants[id]
	if !ok || g.Key != p.PublicKey || !g.Valid() {
		return TrialRange{39000, 39031}, false
	}
	return g.TrialRange, true
}

// AllowTrial changes a grant for the current peer identity.
func (n *Node) AllowTrial(id string, r TrialRange, on bool) error {
	p, ok := n.trialPeer(id)
	if !ok || on && !r.Valid() {
		return errors.New("invalid peer or range")
	}
	m := &n.trials
	m.mu.Lock()
	defer m.mu.Unlock()
	next := maps.Clone(m.grants)
	if next == nil {
		return errors.New("unavailable")
	}
	if on {
		next[id] = trialGrant{r, p.PublicKey}
	} else {
		delete(next, id)
	}
	b, _ := json.Marshal(next)
	f, e := os.CreateTemp(filepath.Dir(m.file), ".trial-")
	if e != nil {
		return e
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, e = f.Write(b)
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if e := os.Rename(f.Name(), m.file); e != nil {
		return e
	}
	m.grants = next
	if stop := m.running[id]; stop != nil {
		stop()
	}
	return nil
}

// CancelTrial cancels the active measurement for a peer.
func (n *Node) CancelTrial(id string) {
	m := &n.trials
	m.mu.Lock()
	defer m.mu.Unlock()
	if stop := m.running[id]; stop != nil {
		stop()
	}
}

type trialRun struct {
	once   sync.Once
	n      *Node
	id     string
	peer   config.Peer
	ctx    context.Context
	cancel context.CancelFunc
	quota  atomic.Int64
	check  func(*config.Config, int) bool
}

func (n *Node) beginTrial(parent context.Context, id string) (*trialRun, string) {
	p, ok := n.trialPeer(id)
	if !ok {
		return nil, "unknown_peer"
	}
	m := &n.trials
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.check == nil {
		return nil, "unsupported"
	}
	if m.running[id] != nil || len(m.running) >= 2 {
		return nil, "busy"
	}
	ctx, cancel := context.WithTimeout(parent, trialWindow)
	m.running[id] = cancel
	return &trialRun{n: n, id: id, peer: p, ctx: ctx, cancel: cancel, check: m.check}, ""
}
func (r *trialRun) finish() {
	r.once.Do(func() {
		r.cancel()
		m := &r.n.trials
		m.mu.Lock()
		delete(m.running, r.id)
		delete(m.progress, r.id)
		m.mu.Unlock()
	})
}
func trialHeader() frame.StreamHeader {
	return frame.StreamHeader{Proto: core.ProtoTCP, Class: core.ClassTunneled, TargetPort: 1, Client: netip.AddrPortFrom(netip.IPv4Unspecified(), 0), Dest: frame.Destination{Host: trialHost, Port: 1}}
}
func isTrial(h frame.StreamHeader) bool {
	return h.Dest.Host == trialHost && h.Dest.Port == 1 && h.Proto == core.ProtoTCP
}
func (r *trialRun) ip() netip.Addr {
	for _, pool := range [][]string{r.peer.IPv4Pool, r.peer.IPv6Pool} {
		for _, s := range pool {
			if a, e := netip.ParseAddr(s); e == nil && !a.IsMulticast() && !a.IsUnspecified() {
				return a
			}
		}
	}
	return netip.Addr{}
}
func (r *trialRun) options(carrier string, listen bool) (map[string]any, string) {
	if strings.HasPrefix(carrier, "managed-") {
		return nil, "managed"
	}
	if _, e := transport.Get(carrier); e != nil {
		return nil, "unsupported"
	}
	switch carrier {
	case "icmp", "raw", "rawip", "ip", "gre", "esp", "ipip", "ipsec", "ipsec-udp":
		return nil, "privileges"
	}
	opts := map[string]any{}
	if listen {
		for _, l := range r.n.Config().TransportListen {
			if l.Transport == carrier {
				opts = maps.Clone(l.Options)
				break
			}
		}
		if (carrier == "https" || carrier == "masque" || carrier == "http2" && opts["tls"] != false) && (opts["cert_file"] == nil || opts["key_file"] == nil) {
			return nil, "certificate"
		}
	} else {
		for _, ep := range r.peer.Endpoints {
			if ep.Transport == carrier {
				opts = maps.Clone(ep.Options)
				break
			}
		}
	}
	return opts, ""
}

// Preserve datagram capabilities while accounting for the trial's own payload.
type trialConn struct {
	transport.Conn
	r *trialRun
}

func (c *trialConn) allow(size int) bool {
	if c.r.quota.Add(int64(size)) > trialBytes {
		c.r.cancel()
		return false
	}
	return true
}
func (c *trialConn) Read(p []byte) (int, error) {
	n, e := c.Conn.Read(p)
	if !c.allow(n) {
		return 0, io.ErrUnexpectedEOF
	}
	return n, e
}
func (c *trialConn) Write(p []byte) (int, error) {
	if !c.allow(len(p)) {
		return 0, io.ErrClosedPipe
	}
	return c.Conn.Write(p)
}

type trialDG struct {
	*trialConn
	dg transport.Datagrammer
}

func (c *trialDG) DatagramsEnabled() bool { return c.dg.DatagramsEnabled() }
func (c *trialDG) MaxDatagramSize() int   { return c.dg.MaxDatagramSize() }
func (c *trialDG) SendDatagram(b []byte) error {
	if !c.allow(len(b)) {
		return io.ErrClosedPipe
	}
	return c.dg.SendDatagram(b)
}
func (c *trialDG) ReceiveDatagram(ctx context.Context) ([]byte, error) {
	p, e := c.dg.ReceiveDatagram(ctx)
	if !c.allow(len(p)) {
		return nil, io.ErrClosedPipe
	}
	return p, e
}
func (r *trialRun) meter(c transport.Conn) transport.Conn {
	tc := &trialConn{c, r}
	if dg, ok := c.(transport.Datagrammer); ok && dg.DatagramsEnabled() {
		return &trialDG{tc, dg}
	}
	return tc
}
func trialConfig() session.ConnConfig {
	return session.ConnConfig{SendBuffer: 2 << 20, ProbeInterval: 100 * time.Millisecond, DeadAfter: 2 * time.Second, ResumeTimeout: time.Second}
}

const trialCaps = crypto.CapUDP | crypto.CapMultipath | crypto.CapDatagrams

func (r *trialRun) listen(msg trialMessage) (int, func(), string) {
	opts, reason := r.options(msg.Carrier, true)
	if reason != "" {
		return 0, nil, reason
	}
	ip := r.ip()
	bind := netip.IPv4Unspecified()
	if ip.Is6() {
		bind = netip.IPv6Unspecified()
	}
	if ip.IsLoopback() {
		bind = ip
	}
	t, _ := transport.Get(msg.Carrier)
	key, e := config.ParsePublicKey(r.peer.PublicKey)
	if e != nil {
		return 0, nil, "identity"
	}
	id := core.NodeID(r.id)
	peers, e := session.NewPeerKeys(map[core.NodeID]ed25519.PublicKey{id: key})
	if e != nil {
		return 0, nil, "identity"
	}
	ctx, cancel := context.WithTimeout(r.ctx, 4*time.Second)
	var ln transport.Listener
	port := msg.Low
	if msg.Port != 0 {
		port = msg.Port
		msg.High = msg.Port
	}
	for ; port <= msg.High && ctx.Err() == nil; port++ {
		if !r.check(r.n.Config(), port) {
			continue
		}
		ln, e = t.Listen(ctx, transport.ListenConfig{Addr: netip.AddrPortFrom(bind, uint16(port)), Options: opts})
		if e == nil {
			break
		}
		if port-msg.Low >= 7 && msg.Port == 0 {
			break
		}
	}
	if ln == nil || e != nil {
		cancel()
		return 0, nil, "unavailable_port"
	}
	acc, e := session.NewAcceptor(session.AcceptorConfig{Local: r.n.identity, Peers: peers, Caps: trialCaps, Conn: trialConfig(),
		Authorize: func(peer, tunnel core.NodeID) bool { return peer == id && tunnel == "" },
		OnSession: func(s session.PeerSession) {
			if msg.Speed || msg.Version == 2 {
				go func() {
					st, h, err := session.AcceptNextStream(ctx, s)
					if err != nil {
						return
					}
					defer func() { _ = st.Close() }()
					if !isTrial(h) {
						return
					}
					_, _ = st.Write([]byte{frame.ReplyOK})
					if msg.Version == 2 {
						if !msg.Speed {
							var ping [8]byte
							for i := 0; i < 8; i++ {
								if _, e := io.ReadFull(st, ping[:]); e != nil {
									return
								}
								if _, e := st.Write(ping[:]); e != nil {
									return
								}
							}
							return
						}
						got, e := io.Copy(io.Discard, io.LimitReader(st, maxSample))
						if e == nil {
							_, _ = st.Write(binary.BigEndian.AppendUint64(nil, uint64(got)))
						}
						return
					}
					if _, err = io.CopyN(io.Discard, st, sampleSize); err == nil {
						_, _ = st.Write([]byte{1})
					}
				}()
			}
		}})
	if e != nil {
		cancel()
		_ = ln.Close()
		return 0, nil, "unsupported"
	}
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		defer func() { _ = acc.Close() }()
		defer func() { _ = ln.Close() }()
		stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
		defer stop()
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		closeConn := context.AfterFunc(ctx, func() { _ = c.Close() })
		defer closeConn()
		if acc.Handle(ctx, r.meter(c), session.PathMeta{Transport: msg.Carrier, Local: c.LocalAddr().String(), Remote: c.RemoteAddr().String()}) == nil {
			<-ctx.Done()
		}
	}()
	return port, func() { cancel(); <-closed }, ""
}
func (r *trialRun) dial(msg trialMessage) TrialResult {
	out := TrialResult{Status: "skipped", Port: msg.Port}
	opts, reason := r.options(msg.Carrier, false)
	if reason != "" {
		out.Reason = reason
		return out
	}
	ip := r.ip()
	if !ip.IsValid() {
		out.Reason = "address"
		return out
	}
	t, _ := transport.Get(msg.Carrier)
	ctx, cancel := context.WithTimeout(r.ctx, 3800*time.Millisecond)
	defer cancel()
	c, err := t.Dial(ctx, transport.Endpoint{Addr: netip.AddrPortFrom(ip, uint16(msg.Port)), Options: opts}, netip.Addr{})
	if err != nil {
		out.Status = "failed"
		out.Reason = doctor.TrialError(msg.Carrier, err, false)
		return out
	}
	defer func() { _ = c.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	key, _ := config.ParsePublicKey(r.peer.PublicKey)
	start := time.Now()
	s, err := session.Dial(ctx, session.DialConfig{Local: r.n.identity, LocalID: core.NodeID(r.n.Config().Node.ID), Peer: core.NodeID(r.id), PeerKey: key, Caps: trialCaps, Conn: trialConfig()}, r.meter(c), session.PathMeta{Transport: msg.Carrier, Local: c.LocalAddr().String(), Remote: c.RemoteAddr().String()})
	if err != nil {
		out.Status = "failed"
		out.Reason = doctor.TrialError(msg.Carrier, err, true)
		return out
	}
	defer func() { _ = s.Close() }()
	if msg.Speed {
		out.Status = "failed"
		out.Reason = "speed"
		st, e := s.OpenStream(ctx, trialHeader())
		if e != nil {
			return out
		}
		defer func() { _ = st.Close() }()
		if msg.Version == 2 {
			block := make([]byte, 64<<10)
			_, _ = rand.Read(block)
			start = time.Now()
			sent := 0
			for sent < maxSample && time.Since(start) < 2*time.Second {
				n, e := st.Write(block)
				if e != nil || n == 0 {
					return out
				}
				sent += n
			}
			if sent < maxSample {
				cw, ok := st.(interface{ CloseWrite() error })
				if !ok || cw.CloseWrite() != nil {
					return out
				}
			}
			var b [8]byte
			if _, e := io.ReadFull(st, b[:]); e != nil || binary.BigEndian.Uint64(b[:]) != uint64(sent) {
				return out
			}
			out.BPS = float64(sent) * 8 / time.Since(start).Seconds()
			out.Status = "ok"
			out.Reason = ""
			return out
		}
		payload := make([]byte, sampleSize)
		_, _ = rand.Read(payload)
		start = time.Now()
		if n, e := st.Write(payload); e != nil || n != sampleSize {
			return out
		}
		var ack [1]byte
		if _, e = io.ReadFull(st, ack[:]); e != nil || ack[0] != 1 {
			return out
		}
		out.BPS = sampleSize * 8 / time.Since(start).Seconds()
		out.Status = "ok"
		out.Reason = ""
		return out
	}
	var m doctor.Result
	if msg.Version == 2 {
		st, e := s.OpenStream(ctx, trialHeader())
		if e != nil {
			out.Status = "failed"
			out.Reason = "no_sample"
			return out
		}
		defer func() { _ = st.Close() }()
		samples, e := pings(ctx, st, 7, 30*time.Millisecond)
		if e == nil && len(samples) == 7 {
			var jitter float64
			for i := 1; i < len(samples); i++ {
				jitter += math.Abs(samples[i] - samples[i-1])
			}
			m.JitterMS = jitter / float64(len(samples)-1)
			m.RTTMS = median(samples)
			if paths := s.Stats().Paths; len(paths) > 0 {
				m.Loss = paths[0].Loss
			}
		}
	} else {
		m = doctor.TrialStats(ctx, s, time.Since(start))
	}
	if ctx.Err() != nil || m.RTTMS <= 0 {
		out.Status = "failed"
		out.Reason = "no_sample"
		return out
	}
	out.RTT = m.RTTMS
	out.Jitter = m.JitterMS
	out.Loss = m.Loss
	out.Score = out.RTT + 2*out.Jitter + 500*out.Loss
	out.Status = "ok"
	if out.Loss > .05 || out.Jitter > 50 {
		out.Status = "unstable"
		out.Reason = "quality"
	}
	return out
}
func (n *Node) serveTrial(ctx context.Context, s session.PeerSession, st session.Stream) {
	defer func() { _ = st.Close() }()
	_ = st.SetWriteDeadline(time.Now().Add(trialWindow))
	_ = st.SetReadDeadline(time.Now().Add(trialWindow))
	if _, err := st.Write([]byte{frame.ReplyOK}); err != nil {
		return
	}
	send := json.NewEncoder(st)
	id := string(s.Peer())
	grant, allowed := n.TrialPermission(id)
	if !allowed {
		_ = send.Encode(trialReply{Code: "permission"})
		return
	}
	run, why := n.beginTrial(ctx, id)
	if why != "" {
		_ = send.Encode(trialReply{Code: why})
		return
	}
	defer run.finish()
	pub, _ := config.ParsePublicKey(run.peer.PublicKey)
	if !pub.Equal(s.PeerKey()) {
		return
	}
	incoming := make(chan trialMessage, 1)
	go func() {
		defer run.cancel()
		d := json.NewDecoder(io.LimitReader(st, 64<<10))
		d.DisallowUnknownFields()
		for {
			var cmd trialMessage
			if d.Decode(&cmd) != nil {
				return
			}
			select {
			case incoming <- cmd:
			case <-run.ctx.Done():
				return
			}
		}
	}()
	go func() {
		select {
		case <-s.Done():
			run.cancel()
		case <-run.ctx.Done():
		}
	}()
	stop := context.AfterFunc(run.ctx, func() { _ = st.Close() })
	defer stop()
	var closeListener func()
	defer func() {
		if closeListener != nil {
			closeListener()
		}
	}()
	if send.Encode(trialReply{Code: "ready", Version: 2}) != nil {
		return
	}
	speeds, checks := 0, 0
	for {
		var cmd trialMessage
		select {
		case <-run.ctx.Done():
			return
		case cmd = <-incoming:
		}
		if closeListener != nil {
			closeListener()
			closeListener = nil
		}
		if cmd.Op == "finish" {
			stop()
			run.finish()
			_ = st.SetWriteDeadline(time.Now().Add(2 * time.Second))
			_ = send.Encode(trialReply{Code: "finished"})
			return
		}
		if cmd.Op == "close" {
			if send.Encode(trialReply{Code: "closed"}) != nil {
				return
			}
			continue
		}
		if cmd.Speed {
			speeds++
		} else {
			checks++
		}
		if speeds > 3 || checks > 64 || len(cmd.Carrier) > 40 || !cmd.Valid() {
			return
		}
		cmd.Low = max(grant.Low, cmd.Low)
		cmd.High = min(grant.High, cmd.High)
		res := trialReply{}
		switch {
		case !cmd.Valid() || cmd.Port != 0 && !cmd.has(cmd.Port):
			res.Code = "range"
		case cmd.Op == "listen":
			res.Port, closeListener, res.Code = run.listen(cmd)
		case cmd.Op == "dial" && cmd.has(cmd.Port) && run.check(n.Config(), cmd.Port):
			res.Row = run.dial(cmd)
		default:
			res.Code = "range"
		}
		if send.Encode(res) != nil {
			return
		}
	}
}

// RunTrials runs the requested carrier measurements.
func (n *Node) RunTrials(ctx context.Context, id string, req TrialRequest) ([]TrialResult, string) {
	if !req.Valid() || len(req.Carriers) == 0 || len(req.Carriers) > 32 || req.Direction != "both" && req.Direction != "forward" && req.Direction != "reverse" {
		return nil, "invalid"
	}
	run, why := n.beginTrial(ctx, id)
	if why != "" {
		return nil, why
	}
	defer run.finish()
	directions := []string{req.Direction}
	if req.Direction == "both" {
		directions = []string{"forward", "reverse"}
	}
	total := len(req.Carriers) * len(directions)
	eligible := 0
	for _, c := range req.Carriers {
		for _, d := range directions {
			if _, why := run.options(c, d == "reverse"); why == "" {
				eligible++
			}
		}
	}
	cutoff := time.Now().Add(time.Duration(eligible*5+5) * time.Second)
	timer := time.AfterFunc(time.Until(cutoff)+18*time.Second, run.cancel)
	defer timer.Stop()
	run.report(nil, total, "probe")
	peer := core.NodeID(id)
	sessions, _ := n.routeSessionsScoped(n.speedTunnel(peer), []core.NodeID{peer}, core.ProtoTCP, core.ClassTunneled, trialHost)
	if len(sessions) == 0 {
		return nil, "offline"
	}
	s := sessions[0].sess
	key, _ := config.ParsePublicKey(run.peer.PublicKey)
	if s.Peer() != peer || !key.Equal(s.PeerKey()) {
		return nil, "offline"
	}
	go func() {
		select {
		case <-s.Done():
			run.cancel()
		case <-run.ctx.Done():
		}
	}()
	st, e := s.OpenStream(run.ctx, trialHeader())
	if e != nil {
		return nil, "offline"
	}
	defer func() { _ = st.Close() }()
	stop := context.AfterFunc(run.ctx, func() { _ = st.Close() })
	defer stop()
	_ = st.SetReadDeadline(time.Now().Add(5 * time.Second))
	send, recv := json.NewEncoder(st), json.NewDecoder(io.LimitReader(st, 64<<10))
	var hello trialReply
	if recv.Decode(&hello) != nil {
		return nil, "unsupported"
	}
	if hello.Code != "ready" {
		if hello.Code == "permission" || hello.Code == "busy" {
			return nil, hello.Code
		}
		return nil, "unsupported"
	}
	if hello.Version < 2 {
		return nil, "unsupported"
	}
	_ = st.SetReadDeadline(time.Now().Add(trialWindow))
	_ = st.SetWriteDeadline(time.Now().Add(trialWindow))
	exchange := func(c trialMessage) trialReply {
		var v trialReply
		if send.Encode(c) != nil || recv.Decode(&v) != nil {
			run.cancel()
			return trialReply{Code: "disconnected"}
		}
		return v
	}
	trial := func(carrier, dir string, port int, speed bool) (row TrialResult) {
		defer func() {
			row.Carrier = carrier
			row.Direction = dir
			if row.Reason == "unsupported" {
				row.Status = "unsupported"
			}
		}()
		row.Status = "skipped"
		if _, why := run.options(carrier, dir == "reverse"); why != "" {
			row.Reason = why
			return
		}
		if run.ctx.Err() != nil || (!speed && time.Now().After(cutoff)) {
			row.Status = "unmeasured"
			row.Reason = "timeout"
			return
		}
		msg := trialMessage{Version: 2, TrialRange: req.TrialRange, Carrier: carrier, Port: port, Speed: speed}
		if dir == "forward" {
			msg.Op = "listen"
			reply := exchange(msg)
			if reply.Code != "" {
				row.Reason = reply.Code
				return
			}
			defer exchange(trialMessage{Op: "close"})
			if !req.has(reply.Port) || port != 0 && port != reply.Port || !run.check(n.Config(), reply.Port) {
				row.Reason = "range"
				return
			}
			msg.Port = reply.Port
			return run.dial(msg)
		}
		p, done, reason := run.listen(msg)
		if reason != "" {
			row.Reason = reason
			return
		}
		defer done()
		msg.Op = "dial"
		msg.Port = p
		reply := exchange(msg)
		if reply.Code != "" {
			row.Reason = reply.Code
			return
		}
		row = reply.Row
		row.Port = p
		if row.RTT < 0 || row.Loss < 0 || row.Loss > 1 || row.Jitter < 0 || row.BPS < 0 {
			return TrialResult{Status: "failed", Reason: "invalid"}
		}
		row.Score = row.RTT + 2*row.Jitter + 500*row.Loss
		return row
	}
	var rows []TrialResult
	for _, carrier := range req.Carriers {
		for _, dir := range []string{"forward", "reverse"} {
			if req.Direction == "both" || req.Direction == dir {
				rows = append(rows, trial(carrier, dir, 0, false))
				run.report(rows, total, "probe")
			}
		}
	}
	rank := func(i int) int {
		switch rows[i].Status {
		case "ok":
			if rows[i].BPS > 0 {
				return 0
			}
			return 1
		case "unstable":
			return 2
		}
		return 3
	}
	less := func(i, j int) bool {
		if rank(i) != rank(j) {
			return rank(i) < rank(j)
		}
		return rows[i].Score < rows[j].Score
	}
	sort.SliceStable(rows, less)
	for i := 0; i < min(3, len(rows)); i++ {
		row := &rows[i]
		if row.Status != "ok" && row.Status != "unstable" {
			break
		}
		run.report(rows, total, "speed")
		sample := trial(row.Carrier, row.Direction, row.Port, true)
		if sample.BPS > 0 {
			row.BPS = sample.BPS
			row.Score += sampleSize * 8000 / row.BPS
		} else {
			row.Reason = "speed_unavailable"
		}
	}
	sort.SliceStable(rows, less)
	if run.ctx.Err() == nil {
		if reply := exchange(trialMessage{Op: "finish"}); reply.Code != "finished" {
			return nil, "disconnected"
		}
	}
	return rows, ""
}

// TrialProgress describes the current stage of a peer measurement.
type TrialProgress struct {
	Rows  []TrialResult `json:"rows"`
	Stage string        `json:"stage"`
	Total int           `json:"total"`
	Tied  bool          `json:"tied"`
}

func (r *trialRun) report(rows []TrialResult, total int, stage string) {
	m := &r.n.trials
	m.mu.Lock()
	defer m.mu.Unlock()
	m.progress[r.id] = TrialProgress{Rows: append([]TrialResult{}, rows...), Total: total, Stage: stage}
}

// TrialProgress returns the latest stage for a paired peer.
func (n *Node) TrialProgress(id string) *TrialProgress {
	m := &n.trials
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.progress[id]
	if !ok {
		return nil
	}
	return &p
}

// TrialTie reports whether the leading measurements are too close to rank.
func TrialTie(rows []TrialResult) bool {
	if len(rows) < 2 || rows[0].Status != "ok" || rows[1].Status != "ok" {
		return false
	}
	return math.Abs(rows[1].Score-rows[0].Score) <= max(2, rows[0].Score*.10)
}
