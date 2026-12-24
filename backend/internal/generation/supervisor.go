package generation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/native"
	"marmot/internal/node"
	"marmot/internal/session"
	"marmot/internal/steering"
)

const control = ".generation"

var valid = regexp.MustCompile("^[A-Za-z0-9]{20,64}$")

type request struct {
	Action, Token  string
	Extended       bool
	Config, Assets []byte
}

// Command runs on the target through the existing root SSH installer.
// No credentials are placed in command arguments or world-readable paths.
func Command(args []string) error {
	if len(args) == 1 && args[0] == "supported" {
		return nil
	}
	if len(args) != 3 || !filepath.IsAbs(args[0]) || !valid.MatchString(args[2]) {
		return errUnavailable
	}
	req := request{Action: args[1], Token: args[2]}
	if req.Action == "receive" || req.Action == "redirect" {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 32769))
		if err != nil || len(data) > 32768 {
			return errUnavailable
		}
		req.Config = data
	}
	if req.Action == "inventory" {
		req.Action = "slots"
		req.Extended = true
	}
	if req.Action == "stage" || req.Action == "members" || req.Action == "reshape" || req.Action == "recover" {
		dir := "next-" + req.Token
		binary := "candidate-" + req.Token
		if req.Action == "recover" {
			dir = "."
			binary = "marmot"
		}
		var err error
		req.Config, err = os.ReadFile(filepath.Join(dir, "node.toml"))
		if err != nil {
			return err
		}
		req.Assets, err = os.ReadFile(filepath.Join(dir, "assets.tar"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if _, err = os.Stat(binary); err != nil {
			return err
		}
	}
	c, err := net.DialTimeout("unix", filepath.Join(args[0], control), time.Second)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(75 * time.Second))
	if err := json.NewEncoder(c).Encode(req); err != nil {
		return err
	}
	if req.Action == "slots" {
		mask, e := io.ReadAll(io.LimitReader(c, 16390))
		if e == nil && req.Extended && bytes.HasPrefix(mask, []byte("v2:")) && len(mask) <= 16387 {
			fmt.Println(string(mask))
			return nil
		}
		if e != nil || len(mask) != 1 || mask[0] == 0 || mask[0] > 15 {
			return errUnavailable
		}
		fmt.Printf("live:%d\n", mask[0])
		return nil
	}
	if err := ack(c); err != nil {
		return err
	}
	if req.Action == "receive" {
		_, err = io.Copy(os.Stdout, io.LimitReader(c, 6))
		return err
	}
	return nil
}

func ack(c net.Conn) error {
	var b [1]byte
	if _, e := io.ReadFull(c, b[:]); e != nil || b[0] != 1 {
		return errUnavailable
	}
	return nil
}

type worker struct {
	opening    atomic.Int64 // selected under supervisor.mu, released after OPEN acknowledgement
	routes     *routeTable
	slot       int
	token, dir string
	cmd        *exec.Cmd
	done       chan struct{}
	release    func()
	book       *ledger
}

func (w *worker) command(op byte) bool {
	if w == nil {
		return false
	}
	c, e := net.DialTimeout("unix", filepath.Join(w.dir, endpoint), time.Second)
	if e != nil {
		return false
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(12 * time.Second))
	_, e = c.Write([]byte{op})
	return e == nil && ack(c) == nil
}

// Don't reject a warm path on a single missed probe. Admission stays
// on the old worker until the candidate reports ready again.
func (w *worker) waitReady() bool {
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		if w.command('r') {
			return true
		}
		select {
		case <-w.done:
			return false
		case <-time.After(200 * time.Millisecond):
		}
	}
	return false
}
func (w *worker) stop() {
	if w == nil {
		return
	}
	if w.book != nil {
		w.book.fold(w.dir)
	}
	_ = w.cmd.Process.Signal(os.Interrupt)
	select {
	case <-w.done:
	case <-time.After(12 * time.Second):
		_ = w.cmd.Process.Kill()
		<-w.done
	}
	if w.release != nil {
		w.release()
	}
	_ = os.RemoveAll(w.dir)
}

type supervisor struct {
	relay         *relay
	kernel        kernelPool
	listeners     *steering.Steering
	routes        *routeTable
	draining      []*worker
	book          ledger
	paused        bool
	base          string
	mu            sync.RWMutex // protects selection and route cutover, not worker I/O
	active, other *worker
	retired       bool
	entry         bool
	candidate     *worker
	share         uint64
	sequence      atomic.Uint64
}

// pick is called under the admission read lock. A flow selects once,
// including UDP flows. Never replay an ambiguous OPEN on the other worker.
func (s *supervisor) pick() *worker {
	if s.candidate != nil && (s.sequence.Add(1)-1)%10 < s.share {
		return s.candidate
	}
	return s.active
}
func (s *supervisor) ramp(w *worker, share uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.candidate = w
	s.share = share
}

func (s *supervisor) Open(ctx context.Context, r steering.Rule, h frame.StreamHeader) (session.Stream, error) {
	return s.OpenWithPrefix(ctx, r, h, nil)
}

// OpenWithPrefix optionally forwards queued bytes on the selected TCP route.
func (s *supervisor) OpenWithPrefix(ctx context.Context, r steering.Rule, h frame.StreamHeader, prefix steering.PrefixReader) (session.Stream, error) {
	s.mu.RLock()
	if s.paused {
		defer s.mu.RUnlock()
		if s.relay != nil {
			packet, err := s.routes.openPacket(r, h)
			if err != nil {
				return nil, err
			}
			return s.relay.open(ctx, packet)
		}
		return nil, errUnavailable
	}
	// Pin only this worker while waiting for the remote reply. Holding
	// the admission read lock here stalls every later reader once a ramp
	// or cutover writer queues behind one slow OPEN.
	w := s.pick()
	if w != nil {
		w.opening.Add(1)
	}
	s.mu.RUnlock()
	if w == nil {
		return nil, errUnavailable
	}
	defer w.opening.Add(-1)
	// The selected worker owns an immutable route table. Resolve even
	// a pre-cutover listener rule against that same generation.
	if w.routes == nil {
		return nil, errUnavailable
	}
	i, ok := w.routes.bySocket[socketKey{r.TunnelID, r.Bind, r.Port, h.Proto}]
	if !ok || h.TargetPort != r.TargetPort {
		return nil, errUnavailable
	}
	h.TargetPort = w.routes.rules[i].TargetPort
	b, err := w.routes.openPacket(r, h)
	if err != nil {
		return nil, err
	}
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(w.dir, endpoint))
	if err != nil {
		return nil, err
	}
	if until, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(until)
	}
	if prefix != nil && h.Proto == core.ProtoTCP {
		data, e := prefix()
		if e != nil {
			_ = c.Close()
			return nil, e
		}
		b = append(b, data...)
	}
	if _, err = c.Write(b); err == nil {
		err = ack(c)
	}
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}

func (s *supervisor) launch(token, bin string, raw, assets []byte, action string) (*worker, error) {
	loaded, err := config.Parse(raw)
	if err != nil || slotOf(raw) < 0 {
		return nil, errUnavailable
	}
	routes, err := compileRoutes(loaded.Config)
	if err != nil {
		return nil, err
	}
	compatible := false
	switch action {
	case "members":
		compatible = routes.members(s.routes)
	case "recover":
		compatible = routes.transition(s.routes) || routes.members(s.routes)
	case "reshape":
		compatible = routes.transition(s.routes)
	default:
		compatible = routes.contains(s.routes)
	}
	if !compatible {
		return nil, errUnavailable
	}
	dir, err := os.MkdirTemp(".", ".plane-")
	if err != nil {
		return nil, err
	}
	if err = prepare(dir, raw, assets); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	cmd := exec.Command(filepath.Join(s.base, bin), "run", "-config", "node.toml") //nolint:gosec // fixed binary or validated transaction token
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	// Every worker uses its own immutable manifest, including after a reboot.
	manifest, err := os.ReadFile(filepath.Join(dir, "fleet", "units"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	units := string(manifest)
	if len(strings.Fields(units)) > 64 {
		_ = os.RemoveAll(dir)
		return nil, errUnavailable
	}
	shared, private := splitUnits(units)
	release, err := s.kernel.acquire(dir, shared)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	cmd.Env = append(os.Environ(), "MARMOT_GENERATION=worker", "MARMOT_METERS=1", "MARMOT_FLEET_PROFILES=1", "MARMOT_MANAGED_UNITS="+units, "MARMOT_NATIVE_UNITS="+private, "MARMOT_SHARED_KERNEL="+shared)
	if err = cmd.Start(); err != nil {
		release()
		_ = os.RemoveAll(dir)
		return nil, err
	}
	w := &worker{release: release, routes: routes, slot: slotOf(raw), token: token, dir: dir, cmd: cmd, done: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(w.done) }()
	for range 300 {
		if w.command('s') {
			w.book = &s.book
			s.book.add(dir)
			return w, nil
		}
		select {
		case <-w.done:
			w.stop()
			return nil, errUnavailable
		case <-time.After(100 * time.Millisecond):
		}
	}
	w.stop()
	return nil, errUnavailable
}

func slotOf(raw []byte) int {
	const prefix = "# fleet-slot="
	if !bytes.HasPrefix(raw, []byte(prefix)) {
		return 0
	}
	line, _, _ := bytes.Cut(raw[len(prefix):], []byte("\n"))
	n, e := strconv.ParseUint(string(line), 10, 16)
	if e != nil {
		return -1
	}
	return int(n)
}

func (s *supervisor) occupied() *big.Int {
	mask := new(big.Int)
	mask.SetBit(mask, s.active.slot, 1)
	if s.other != nil {
		mask.SetBit(mask, s.other.slot, 1)
	}
	for _, w := range s.draining {
		mask.SetBit(mask, w.slot, 1)
	}
	return mask
}

func reap(w *worker) bool {
	if w.opening.Load() != 0 {
		return false
	}
	select {
	case <-w.done:
	default:
		if !w.command('i') {
			return false
		}
	}
	w.stop()
	return true
}

func (s *supervisor) change(q request) bool {
	if !valid.MatchString(q.Token) {
		return false
	}
	switch q.Action {
	case "receive", "redirect":
		return s.handoff(q)
	case "end-handoff":
		return s.stopRelay(q.Token)
	case "commit-handoff":
		if s.relay == nil || s.relay.spec.Token != q.Token || s.relay.listener != nil {
			return false
		}
		s.relay.committed = true
		return true
	case "supports-members", "supports-layout", "supports-handoff":
		return true
	case "pause-members", "resume-members":
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.active.token != q.Token {
			return false
		}
		s.paused = q.Action == "pause-members"
		return true
	case "idle":
		// Reap retired generations only when their streams are already gone.
		// Never grant a reservation during an uncommitted switch.
		if !s.mu.TryLock() {
			return false
		}
		defer s.mu.Unlock()
		if s.active == nil || s.active.opening.Load() != 0 {
			return false
		}
		if r := s.relay; r != nil {
			if r.listener != nil || r.accepting(time.Now()) || r.active.Load() != 0 {
				return false
			}
		}
		if s.other != nil || s.candidate != nil {
			return false
		}
		s.draining = slices.DeleteFunc(s.draining, reap)
		return len(s.draining) == 0 && s.active.command('i')
	case "stage", "reshape", "members":
		if s.relay != nil && (s.paused || q.Action != "stage") {
			return false
		}
		slot := slotOf(q.Config)
		if slot < 0 || s.active.token == q.Token || s.occupied().Bit(slot) != 0 {
			return false
		}
		if s.other != nil {
			if !s.retired {
				return false
			}
			s.draining = append(s.draining, s.other)
			s.other = nil
		}
		w, e := s.launch(q.Token, "candidate-"+q.Token, q.Config, q.Assets, q.Action)
		if e != nil {
			return false
		}
		s.other = w
		s.retired = false
		return true
	case "check":
		return s.other != nil && s.other.token == q.Token && s.other.command('r')
	case "switch", "recover":
		if s.active.token == q.Token {
			return s.active.command('a')
		}
		if q.Action == "recover" && s.other == nil {
			w, e := s.launch(q.Token, "marmot", q.Config, q.Assets, q.Action)
			if e != nil {
				return false
			}
			s.other = w
		}
		if s.other == nil || s.other.token != q.Token {
			return false
		}
		if q.Action == "switch" && !s.other.waitReady() {
			return false
		}
		if q.Action == "switch" && s.entry && s.other.routes.contains(s.routes) {
			defer s.ramp(nil, 0)
			for _, share := range []uint64{1, 5} {
				s.ramp(s.other, share)
				time.Sleep(time.Second)
				if !s.other.command('r') {
					s.ramp(nil, 0)
					if !s.other.waitReady() {
						return false
					}
					s.ramp(s.other, share)
					time.Sleep(time.Second)
					if !s.other.command('r') {
						return false
					}
				}
			}
		}
		if !s.active.command('p') {
			return false
		}
		if !s.other.command('a') {
			s.active.command('a')
			return false
		}
		commit := func() {
			s.mu.Lock()
			s.routes = s.other.routes
			s.active, s.other = s.other, s.active
			s.candidate = nil
			s.share = 0
			s.mu.Unlock()
		}
		if s.listeners == nil {
			commit()
		} else {
			apply := s.listeners.Cutover
			if s.other.routes.members(s.routes) && !s.other.routes.contains(s.routes) {
				apply = s.listeners.SwitchPeers
			}
			if err := apply(s.other.routes.rules, commit); err != nil {
				s.other.command('p')
				s.active.command('a')
				return false
			}
		}
		s.retired = q.Action == "recover"
		if s.retired && s.listeners != nil {
			s.listeners.ReapRetired(true)
		}
		return true
	case "discard":
		if s.active.token == q.Token {
			return false
		}
		if s.other != nil && s.other.token == q.Token {
			s.retired = true
		}
		return true
	case "finish":
		if s.active.token != q.Token {
			return false
		}
		if s.listeners != nil {
			s.listeners.ReapRetired(true)
		}
		s.retired = true
		return true
	}
	return false
}

// Supervise keeps user sockets bound while two generations overlap.
func Supervise(ctx context.Context, cfg *config.Config, sample func(context.Context, func() node.Status)) error {
	routes, e := compileRoutes(cfg)
	if e != nil {
		return e
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	s := &supervisor{base: filepath.Dir(exe), entry: routes.entry, routes: routes}
	if _, err := os.Stat(filepath.Join(s.base, "retiring")); err == nil {
		s.paused = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	s.book.countFile = ".worker-count"
	token, e := os.ReadFile(filepath.Join(s.base, "current"))
	if e != nil || !valid.Match(token) {
		return errUnavailable
	}
	raw, e := os.ReadFile("node.toml")
	if e != nil {
		return e
	}
	assets, e := os.ReadFile("assets.tar")
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	s.kernel.start = native.StartKernel
	s.kernel.links = map[string]*sharedLink{}
	stopKernel, e := serveKernel(ctx, &s.kernel)
	if e != nil {
		return e
	}
	defer stopKernel()
	s.active, e = s.launch(string(token), "marmot", raw, assets, "stage")
	if e != nil {
		return e
	}
	defer func() {
		for _, w := range s.draining {
			w.stop()
		}
		s.other.stop()
		s.active.stop()
	}()
	l, e := listen(control)
	if e != nil {
		return e
	}
	defer func() { _ = l.Close() }()
	st, e := steering.New(steering.Config{Opener: s, MaxPerClient: cfg.Steering.MaxConnsPerIP, UDPIdleTimeout: cfg.Session.UDPIdleTimeout.D()})
	if e != nil {
		return e
	}
	defer func() { _ = st.Close() }()
	if e := st.Update(routes.rules); e != nil {
		return e
	}
	s.listeners = st
	s.book.ports = st.Ports
	closeStats, e := publish(".totals", s.book.snapshot)
	if e != nil {
		return e
	}
	defer closeStats()
	parent, cancel := context.WithCancel(ctx)
	sampled := make(chan struct{})
	go func() { defer close(sampled); sample(parent, s.book.snapshot) }()
	defer func() { cancel(); <-sampled }()
	if !s.active.command('a') {
		return errUnavailable
	}
	if e := s.restoreRelay(); e != nil {
		return e
	}
	defer func() { s.relay.close() }()
	var last time.Time
	for ctx.Err() == nil {
		select {
		case <-s.active.done:
			return errUnavailable
		default:
		}
		if time.Since(last) > time.Second {
			last = time.Now()
			st.ReapRetired(false)
			if s.retired && s.other != nil {
				s.draining = append(s.draining, s.other)
				s.other = nil
			}
			s.draining = slices.DeleteFunc(s.draining, reap)
			s.checkDrain()
		}
		_ = l.(*net.UnixListener).SetDeadline(time.Now().Add(500 * time.Millisecond))
		conn, err := l.Accept()
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				continue
			}
			return err
		}
		_ = conn.SetDeadline(time.Now().Add(75 * time.Second))
		var q request
		if json.NewDecoder(io.LimitReader(conn, 8<<20)).Decode(&q) == nil {
			if q.Action == "slots" && valid.MatchString(q.Token) {
				mask := s.occupied()
				if q.Extended {
					_, _ = io.WriteString(conn, "v2:"+mask.Text(16))
				} else {
					// Legacy controllers cannot safely allocate above slot three.
					if mask.BitLen() > 4 {
						mask.SetInt64(15)
					}
					_, _ = conn.Write([]byte{byte(mask.Uint64())})
				}
			} else if s.change(q) {
				_, _ = conn.Write([]byte{1})
				if q.Action == "receive" {
					_, _ = fmt.Fprintln(conn, s.relay.listener.Addr().(*net.TCPAddr).Port)
				}
			}
		}
		_ = conn.Close()
	}
	return nil
}
