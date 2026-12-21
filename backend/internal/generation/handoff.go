package generation

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"sync/atomic"
	"time"

	"marmot/internal/handoff"
	"marmot/internal/session"
)

const relayFile = ".entry-handoff"
const grace = 30 * time.Second

// One short-lived trust domain per removal. Admission and shutdown are
// serialized with supervisor.Open. Existing streams never redial.
type relay struct {
	spec      handoff.Spec
	config    *tls.Config
	listener  net.Listener
	seq       atomic.Uint64
	active    atomic.Int64
	until     time.Time
	committed bool
}
type relayStream struct {
	*tls.Conn
	owner  *relay
	closed atomic.Bool
}

func (c *relayStream) Close() error {
	if !c.closed.CompareAndSwap(false, true) {
		return nil
	}
	defer c.owner.active.Add(-1)
	return c.Conn.Close()
}
func (r *relay) dial(ctx context.Context, addr string, packet []byte) (*tls.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	conn, err := (&tls.Dialer{Config: r.config}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	c := conn.(*tls.Conn)
	until, _ := ctx.Deadline()
	_ = c.SetDeadline(until)
	if _, err = c.Write(packet); err == nil {
		err = ack(c)
	}
	if err != nil {
		_ = c.Close()
		return nil, errUnavailable
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}
func (r *relay) accepting(now time.Time) bool { return r.until.IsZero() || now.Before(r.until) }
func (r *relay) open(ctx context.Context, packet []byte) (session.Stream, error) {
	if r.listener != nil || !r.accepting(time.Now()) {
		return nil, errUnavailable
	}
	targets := r.spec.Targets
	first := int((r.seq.Add(1) - 1) % uint64(len(targets)))
	for i := range targets {
		c, err := r.dial(ctx, targets[(i+first)%len(targets)], packet)
		if err == nil {
			r.active.Add(1)
			return &relayStream{Conn: c, owner: r}, nil
		}
		// A lost ACK can mean the remote worker already opened the service.
		if errors.Is(err, errUnavailable) || ctx.Err() != nil {
			break
		}
	}
	return nil, errUnavailable
}

func (r *relay) serve(s *supervisor, routes *routeTable) {
	limit := make(chan struct{}, 128)
	for {
		c, err := r.listener.Accept()
		if err != nil {
			return
		}
		select {
		case limit <- struct{}{}:
		default:
			_ = c.Close()
			continue
		}
		go func() {
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			var b [1]byte
			_, e := io.ReadFull(c, b[:])
			<-limit
			if e == nil {
				switch b[0] {
				case 'o', 'O':
					forward(context.Background(), s, routes, b[0], c)
					return
				case '?':
					_, _ = c.Write([]byte{1})
				}
			}
			_ = c.Close()
		}()
	}
}
func (r *relay) close() {
	if r != nil && r.listener != nil {
		_ = r.listener.Close()
	}
}
func (s *supervisor) setupRelay(spec handoff.Spec, recovering bool) error {
	if !s.entry || s.relay != nil || !valid.MatchString(spec.Token) {
		return errUnavailable
	}
	cfg, err := spec.TLS()
	if err != nil {
		return err
	}
	r := &relay{spec: spec, config: cfg}
	if spec.Listen != "" {
		addr, e := netip.ParseAddrPort(spec.Listen)
		if e != nil || !addr.Addr().IsGlobalUnicast() || len(spec.Targets) > 0 {
			return errUnavailable
		}
		l, err := tls.Listen("tcp", spec.Listen, cfg)
		if err != nil && !recovering {
			l, err = tls.Listen("tcp", net.JoinHostPort(addr.Addr().String(), "0"), cfg)
		}
		if err != nil {
			return err
		}
		r.listener = l
		r.spec.Listen = l.Addr().String()
	} else {
		if len(spec.Targets) == 0 || len(spec.Targets) > 16 {
			return errUnavailable
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for _, dst := range spec.Targets {
			a, e := netip.ParseAddrPort(dst)
			if e != nil || !a.Addr().IsGlobalUnicast() || a.Port() == 0 {
				return errUnavailable
			}
			if !recovering {
				c, e := r.dial(ctx, dst, []byte{'?'})
				if e != nil {
					return e
				}
				_ = c.Close()
			}
		}
	}
	if !recovering {
		data, e := json.Marshal(r.spec)
		if e == nil {
			e = os.WriteFile(relayFile+".tmp", data, 0600)
		}
		if e == nil {
			e = os.Rename(relayFile+".tmp", relayFile)
		}
		if e != nil {
			r.close()
			return e
		}
	}
	s.mu.Lock()
	s.relay = r
	s.paused = r.listener == nil
	s.mu.Unlock()
	if r.listener != nil {
		go r.serve(s, s.routes)
	}
	return nil
}

func (s *supervisor) restoreRelay() error {
	data, e := os.ReadFile(relayFile)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	var spec handoff.Spec
	if json.Unmarshal(data, &spec) != nil {
		return errUnavailable
	}
	return s.setupRelay(spec, true)
}

func (s *supervisor) stopRelay(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.relay == nil || s.relay.spec.Token != token {
		return true
	}
	if err := os.Remove(relayFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false
	}
	s.relay.close()
	s.relay = nil
	s.paused = false
	return true
}

func (s *supervisor) handoff(q request) bool {
	var spec handoff.Spec
	if json.Unmarshal(q.Config, &spec) != nil || spec.Token != q.Token || (q.Action == "receive") != (spec.Listen != "") {
		return false
	}
	return s.setupRelay(spec, false) == nil
}

// Start the grace clock only after all original workers have drained.
// Already forwarded connections count independently of worker statistics.
func (s *supervisor) checkDrain() {
	r := s.relay
	if r == nil || !r.committed || r.listener != nil || !r.until.IsZero() || s.other != nil || len(s.draining) > 0 {
		return
	}
	if s.active.command('i') {
		s.mu.Lock()
		r.until = time.Now().Add(grace)
		s.mu.Unlock()
	}
}
