package generation

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"marmot/internal/config"
	"marmot/internal/frame"
	"marmot/internal/node"
	"marmot/internal/session"
	"marmot/internal/steering"
)

const control = ".generation"

var valid = regexp.MustCompile("^[A-Za-z0-9]{20,64}$")

type request struct {
	Action, Token  string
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
	if req.Action == "stage" || req.Action == "recover" {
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
	return ack(c)
}

func ack(c net.Conn) error {
	var b [1]byte
	if _, e := io.ReadFull(c, b[:]); e != nil || b[0] != 1 {
		return errUnavailable
	}
	return nil
}

type worker struct {
	token, dir string
	cmd        *exec.Cmd
	done       chan struct{}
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
	_ = os.RemoveAll(w.dir)
}

type supervisor struct {
	book          ledger
	base          string
	mu            sync.RWMutex // a writer waits for the OPEN handshake, never the lifetime of a stream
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

func (s *supervisor) Open(ctx context.Context, _ steering.Rule, h frame.StreamHeader) (session.Stream, error) {
	b, err := h.MarshalBinary()
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	w := s.pick()
	if w == nil {
		return nil, errUnavailable
	}
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(w.dir, endpoint))
	if err != nil {
		return nil, err
	}
	if until, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(until)
	}
	if _, err = c.Write(append([]byte{'o'}, b...)); err == nil {
		err = ack(c)
	}
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}

func (s *supervisor) launch(token, bin string, raw, assets []byte) (*worker, error) {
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
	cmd.Env = append(os.Environ(), "MARMOT_GENERATION=worker", "MARMOT_METERS=1")
	if err = cmd.Start(); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	w := &worker{token: token, dir: dir, cmd: cmd, done: make(chan struct{})}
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

func (s *supervisor) change(q request) bool {
	if !valid.MatchString(q.Token) {
		return false
	}
	switch q.Action {
	case "stage":
		if s.active.token == q.Token {
			return false
		}
		if s.other != nil {
			if !s.retired || !s.other.command('i') {
				return false
			}
			s.other.stop()
			s.other = nil
		}
		w, e := s.launch(q.Token, "candidate-"+q.Token, q.Config, q.Assets)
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
			w, e := s.launch(q.Token, "marmot", q.Config, q.Assets)
			if e != nil {
				return false
			}
			s.other = w
		}
		if s.other == nil || s.other.token != q.Token {
			return false
		}
		if q.Action == "switch" && !s.other.command('r') {
			return false
		}
		if q.Action == "switch" && s.entry {
			defer s.ramp(nil, 0)
			for _, share := range []uint64{1, 5} {
				s.ramp(s.other, share)
				time.Sleep(time.Second)
				if !s.other.command('r') {
					return false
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
		s.mu.Lock()
		s.active, s.other = s.other, s.active
		s.candidate = nil
		s.share = 0
		s.mu.Unlock()
		s.retired = q.Action == "recover"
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
		s.retired = true
		return true
	}
	return false
}

// Supervise keeps user sockets bound while two generations overlap.
func Supervise(ctx context.Context, cfg *config.Config, sample func(context.Context, func() node.Status)) error {
	r, e := rule(cfg)
	if e != nil {
		return e
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	s := &supervisor{base: filepath.Dir(exe), entry: r.Bind == "0.0.0.0"}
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
	s.active, e = s.launch(string(token), "marmot", raw, assets)
	if e != nil {
		return e
	}
	defer func() { s.other.stop(); s.active.stop() }()
	l, e := listen(control)
	if e != nil {
		return e
	}
	defer func() { _ = l.Close() }()
	st, e := steering.New(steering.Config{Opener: s, UDPIdleTimeout: cfg.Session.UDPIdleTimeout.D()})
	if e != nil {
		return e
	}
	defer func() { _ = st.Close() }()
	if e := st.Update([]steering.Rule{r}); e != nil {
		return e
	}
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
	var last time.Time
	for ctx.Err() == nil {
		select {
		case <-s.active.done:
			return errUnavailable
		default:
		}
		if s.retired && s.other != nil && time.Since(last) > time.Second {
			last = time.Now()
			select {
			case <-s.other.done:
				s.other.stop()
				s.other = nil
			default:
				if s.other.command('i') {
					s.other.stop()
					s.other = nil
				}
			}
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
		if json.NewDecoder(io.LimitReader(conn, 8<<20)).Decode(&q) == nil && s.change(q) {
			_, _ = conn.Write([]byte{1})
		}
		_ = conn.Close()
	}
	return nil
}
