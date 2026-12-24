// Package steering binds the user-facing ports Marmot is told to carry and
// hands every connection or UDP flow to a peer stream. Ports that are not
// listed are never bound, so they keep reaching whatever listens on them:
// bypass is implicit and cannot lock the server out.
package steering

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"reflect"
	"slices"
	"sort"
	"sync"
	"time"

	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/session"
)

// openTimeout bounds how long a new user connection waits for a stream.
const openTimeout = 10 * time.Second

// Rule is the policy of one user-facing port.
type Rule struct {
	QuotaCounter *core.QuotaCounter `json:"-"` // optional service-scoped account
	TunnelID     core.NodeID        // optional; empty for legacy node-level steering
	Bind         string             // optional bind IP; empty = wildcard dual-stack
	Port         uint16
	Class        core.Class
	Protos       []core.Proto
	TargetPort   uint16
	Peers        []core.NodeID // empty = any peer (legacy)
	QuotaBytes   uint64        // 0 = unlimited
	RateBps      int64         // 0 = unlimited
}

type portKey struct {
	bind     string
	port     uint16
	protoSet uint8 // bit 0 = TCP, bit 1 = UDP
}

func protoMask(ps []core.Proto) uint8 {
	var m uint8
	for _, p := range ps {
		switch p {
		case core.ProtoTCP:
			m |= 1
		case core.ProtoUDP:
			m |= 2
		}
	}
	return m
}

func (r Rule) key() portKey {
	return portKey{bind: r.Bind, port: r.Port, protoSet: protoMask(r.Protos)}
}

func (r Rule) has(p core.Proto) bool { return slices.Contains(r.Protos, p) }

// Opener opens a stream toward the peer that should carry rule's traffic.
// The node implements it; in Phase 2 the scheduler does.
type Opener interface {
	Open(ctx context.Context, rule Rule, h frame.StreamHeader) (session.Stream, error)
}

// PrefixReader may be called once, synchronously, after route selection.
type PrefixReader func() ([]byte, error)

type prefixOpener interface {
	OpenWithPrefix(context.Context, Rule, frame.StreamHeader, PrefixReader) (session.Stream, error)
}

// OpenTCP allows a local worker to pipeline queued TCP bytes with OPEN.
// Legacy openers leave all data on the socket for the regular pipe.
func OpenTCP(ctx context.Context, o Opener, r Rule, h frame.StreamHeader, c net.Conn, charge func(int) error) (session.Stream, error) {
	if next, ok := o.(prefixOpener); ok && h.Proto == core.ProtoTCP && r.QuotaBytes == 0 && r.RateBps == 0 {
		return next.OpenWithPrefix(ctx, r, h, func() ([]byte, error) {
			b := readPrefix(c)
			if len(b) > 0 && charge != nil {
				if err := charge(len(b)); err != nil {
					return nil, err
				}
			}
			return b, nil
		})
	}
	return o.Open(ctx, r, h)
}

// Config configures Steering.
type Config struct {
	Opener         Opener
	MaxPerClient   int // connections and flows per user address; 0 = unlimited
	UDPIdleTimeout time.Duration
	Logger         *slog.Logger
}

// Steering owns the user-facing listeners.
type Steering struct {
	cfg Config
	log *slog.Logger

	clients clientLimit

	mu    sync.Mutex
	ports map[portKey]*port
}

// New creates a Steering with no ports; call Update to bind them.
func New(cfg Config) (*Steering, error) {
	if cfg.Opener == nil {
		return nil, errors.New("steering: opener required")
	}
	if cfg.UDPIdleTimeout <= 0 {
		return nil, errors.New("steering: udp idle timeout must be positive")
	}
	log := cfg.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := &Steering{cfg: cfg, log: log, ports: make(map[portKey]*port)}
	s.SetMaxPerClient(cfg.MaxPerClient)
	return s, nil
}

// Update applies a new rule set. Ports whose protocols did not change keep
// their listeners and connections and only pick up the new rule; if the owner
// (TunnelID, TargetPort or Peers) changed, existing UDP flows are reset so
// stale flows are never carried over to a new destination. Removed ports are
// closed; new ports are bound.
func (s *Steering) Update(rules []Rule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	want := make(map[portKey]Rule, len(rules))
	usedProto := make(map[struct {
		bind string
		port uint16
	}]uint8, len(rules))
	for _, r := range rules {
		k := r.key()
		bp := struct {
			bind string
			port uint16
		}{r.Bind, r.Port}
		if usedProto[bp]&k.protoSet != 0 {
			return fmt.Errorf("steering: conflicting protocol binding on %s:%d", r.Bind, r.Port)
		}
		usedProto[bp] |= k.protoSet
		want[k] = r
	}
	for k, cur := range s.ports {
		r, keep := want[k]
		prev := cur.rule()
		if keep && r.QuotaCounter == prev.QuotaCounter && slices.Equal(r.Protos, prev.Protos) {
			ownerChanged := prev.TunnelID != r.TunnelID || prev.TargetPort != r.TargetPort || !slices.Equal(prev.Peers, r.Peers)
			cur.setRule(r)
			if ownerChanged && cur.udp != nil {
				cur.udp.resetFlows()
			}
			delete(want, k)
			continue
		}
		cur.close()
		delete(s.ports, k)
	}
	var errs []error
	for _, r := range sortedRules(want) {
		p, err := s.bind(r)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		s.ports[r.key()] = p
		p.start()
	}
	return errors.Join(errs...)
}

// Extend publishes an additive listener set as one batch. The commit
// callback swaps admission to the prepared worker and must not re-enter
// Steering. A failed bind leaves existing connections and counters intact.
func (s *Steering) Extend(rules []Rule, commit func()) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transitionLocked(rules, false, false, commit)
}

// Cutover installs compatible target changes and closes admission on
// retired listeners. Existing TCP streams and UDP flows keep their worker.
func (s *Steering) Cutover(rules []Rule, commit func()) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transitionLocked(rules, true, false, commit)
}

// SwitchPeers updates only the admitted peers. Existing UDP flows keep their stream.
func (s *Steering) SwitchPeers(rules []Rule, commit func()) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transitionLocked(rules, false, true, commit)
}

func (s *Steering) transitionLocked(rules []Rule, cutover, members bool, commit func()) error {
	want := make(map[portKey]Rule, len(rules))
	added := make([]Rule, 0)
	for _, r := range rules {
		k := r.key()
		if _, ok := want[k]; ok || k.protoSet == 0 {
			return errors.New("steering: invalid or duplicate rule")
		}
		want[k] = r
		if current := s.ports[k]; current != nil {
			prev := current.rule()
			if members {
				prev.Peers = r.Peers
			}
			if cutover {
				prev.TargetPort = r.TargetPort
			}
			if current.sealed || !reflect.DeepEqual(prev, r) {
				return errors.New("steering: socket ownership conflict")
			}
		} else {
			if members {
				return errors.New("steering: unknown member socket")
			}
			added = append(added, r)
		}
	}
	if !cutover {
		for k, p := range s.ports {
			if _, ok := want[k]; !ok && !p.retired.Load() {
				return errors.New("steering: missing existing rule")
			}
		}
	}
	staged := make([]*port, 0, len(added))
	for _, r := range added {
		p, err := s.bind(r)
		if err != nil {
			for _, pending := range staged {
				pending.close()
			}
			return err
		}
		staged = append(staged, p)
	}
	commit()
	for k, p := range s.ports {
		r, keep := want[k]
		if keep {
			if old := p.rule(); old.TargetPort != r.TargetPort || !slices.Equal(old.Peers, r.Peers) {
				p.setRule(r)
			}
			p.retired.Store(false)
		} else {
			p.retired.Store(true)
		}
	}
	for _, p := range staged {
		s.ports[p.rule().key()] = p
		p.start()
	}
	return nil
}

// ReapRetired releases committed listeners without closing accepted
// connections. UDP sockets stay open for replies until their last flow ends.
// Before the journal decision a rollback can still reactivate the same port.
func (s *Steering) ReapRetired(finalize bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, p := range s.ports {
		if !p.retired.Load() {
			continue
		}
		if finalize && !p.sealed {
			p.sealed = true
			if p.tcp != nil {
				_ = p.tcp.Close()
			}
		}
		if !p.sealed {
			continue
		}
		tcp, udp := p.active()
		if tcp == 0 && udp == 0 {
			p.close()
			delete(s.ports, k)
		}
	}
}

func protoNames(ps []core.Proto) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.String()
	}
	return out
}

func sortedRules(m map[portKey]Rule) []Rule {
	out := make([]Rule, 0, len(m))
	for _, r := range m {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		if out[i].Bind != out[j].Bind {
			return out[i].Bind < out[j].Bind
		}
		return protoMask(out[i].Protos) < protoMask(out[j].Protos)
	})
	return out
}

func (s *Steering) bind(r Rule) (*port, error) {
	p, err := listen(s, r)
	if err == nil {
		s.log.Info("port bound", "port", r.Port, "class", r.Class.String(), "protos", protoNames(r.Protos), "target_port", r.TargetPort)
		return p, nil
	}
	if owner := portOwner(r.Port); owner != "" {
		return nil, fmt.Errorf("port %d is already used by %s: %w", r.Port, owner, err)
	}
	return nil, fmt.Errorf("port %d: %w", r.Port, err)
}

// PortStatus describes one bound port. Byte counts are cumulative since
// the port was bound: In is from users into the tunnel, Out back to users.
type PortStatus struct {
	Rule          Rule
	ActiveTCP     int
	ActiveUDP     int
	BytesIn       int64
	BytesOut      int64
	QuotaExceeded bool
}

// Ports returns the bound ports, sorted.
func (s *Steering) Ports() []PortStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]PortStatus, 0, len(s.ports))
	for _, p := range s.ports {
		tcp, udp := p.active()
		r := p.rule()
		in, bo := p.bytesIn.Load(), p.bytesOut.Load()
		out = append(out, PortStatus{
			Rule:          r,
			ActiveTCP:     tcp,
			ActiveUDP:     udp,
			BytesIn:       in,
			BytesOut:      bo,
			QuotaExceeded: p.overQuota(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Rule.Port < out[j].Rule.Port })
	return out
}

// Close unbinds every port and ends every connection through it.
func (s *Steering) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, p := range s.ports {
		p.close()
		delete(s.ports, k)
	}
	return nil
}
