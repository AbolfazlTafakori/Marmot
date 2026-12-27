// Package doctor probes every configured peer candidate through its real
// transport and Noise IK handshake, measuring dial time, handshake RTT,
// in-session latency/jitter/loss, and datagram capability.
package doctor

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/mesh"
	"marmot/internal/session"
	"marmot/internal/transport"
)

const (
	defaultDialTimeout   = 5 * time.Second
	defaultProbeDuration = 800 * time.Millisecond
	defaultProbeInterval = 150 * time.Millisecond
	defaultConcurrency   = 4
)

// Target is one peer and its expanded candidate paths to test.
type Target struct {
	Peer       core.NodeID
	PeerKey    ed25519.PublicKey
	Candidates []mesh.Candidate
}

// Config controls how Probe dials and measures candidates.
type Config struct {
	Local         *crypto.Identity
	LocalID       core.NodeID
	DialTimeout   time.Duration
	ProbeDuration time.Duration
	ProbeInterval time.Duration
	Concurrency   int
}

func (c *Config) normalize() {
	if c.DialTimeout <= 0 {
		c.DialTimeout = defaultDialTimeout
	}
	if c.ProbeDuration <= 0 {
		c.ProbeDuration = defaultProbeDuration
	}
	if c.ProbeInterval <= 0 {
		c.ProbeInterval = defaultProbeInterval
	}
	if c.Concurrency <= 0 {
		c.Concurrency = defaultConcurrency
	}
}

// Result is the diagnostic outcome for one candidate path.
type Result struct {
	Peer            string  `json:"peer"`
	Transport       string  `json:"transport"`
	Local           string  `json:"local,omitempty"`
	Remote          string  `json:"remote"`
	OK              bool    `json:"ok"`
	Status          string  `json:"status"`
	Error           string  `json:"error,omitempty"`
	Hint            string  `json:"hint,omitempty"`
	DialMS          float64 `json:"dial_ms,omitempty"`
	NoiseMS         float64 `json:"noise_ms,omitempty"`
	RTTMS           float64 `json:"rtt_ms,omitempty"`
	JitterMS        float64 `json:"jitter_ms,omitempty"`
	Loss            float64 `json:"loss,omitempty"`
	SessionVersion  int     `json:"session_version,omitempty"`
	Datagram        bool    `json:"datagram,omitempty"`
	MaxDatagramSize int     `json:"max_datagram_size,omitempty"`
	Score           float64 `json:"score,omitempty"`
}

type job struct {
	peer    core.NodeID
	peerKey ed25519.PublicKey
	cand    mesh.Candidate
}

// Probe tests every candidate across targets concurrently and returns results
// sorted best-first (OK paths by Score ascending, then failures).
func Probe(ctx context.Context, cfg Config, targets []Target) []Result {
	cfg.normalize()
	var jobs []job
	for _, t := range targets {
		for _, c := range t.Candidates {
			jobs = append(jobs, job{peer: t.Peer, peerKey: t.PeerKey, cand: c})
		}
	}
	if len(jobs) == 0 {
		return nil
	}

	results := make([]Result, len(jobs))
	sem := make(chan struct{}, cfg.Concurrency)
	var wg sync.WaitGroup
	for i := range jobs {
		jb := jobs[i]
		wg.Add(1)
		go func(idx int, jb job) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = failedResult(jb, "canceled", ctx.Err())
				return
			}
			results[idx] = probeOne(ctx, cfg, jb)
		}(i, jb)
	}
	wg.Wait()

	sort.SliceStable(results, func(i, j int) bool {
		if results[i].OK != results[j].OK {
			return results[i].OK
		}
		if results[i].OK {
			return results[i].Score < results[j].Score
		}
		return results[i].Peer < results[j].Peer
	})
	return results
}

func probeOne(ctx context.Context, cfg Config, jb job) Result {
	res := Result{
		Peer:      string(jb.peer),
		Transport: jb.cand.Transport,
		Remote:    jb.cand.Remote.String(),
	}
	if jb.cand.Local.IsValid() {
		res.Local = jb.cand.Local.String()
	}

	tr, err := transport.Get(jb.cand.Transport)
	if err != nil {
		res.Status = "unavailable"
		res.Error = err.Error()
		res.Hint = "transport not compiled into this binary"
		return res
	}

	dctx, cancel := context.WithTimeout(ctx, cfg.DialTimeout)
	defer cancel()

	t0 := time.Now()
	conn, err := tr.Dial(dctx, transport.Endpoint{Addr: jb.cand.Remote, Options: jb.cand.Options}, jb.cand.Local)
	if err != nil {
		return classifyDialErr(res, err)
	}
	res.DialMS = ms(time.Since(t0))

	if dg, ok := conn.(transport.Datagrammer); ok && dg.DatagramsEnabled() {
		res.Datagram = true
		res.MaxDatagramSize = dg.MaxDatagramSize()
	}

	meta := session.PathMeta{Transport: jb.cand.Transport, Local: conn.LocalAddr().String(), Remote: conn.RemoteAddr().String()}
	t1 := time.Now()
	s, err := session.Dial(dctx, session.DialConfig{
		Local:   cfg.Local,
		LocalID: cfg.LocalID,
		Peer:    jb.peer,
		PeerKey: jb.peerKey,
		Caps:    crypto.CapUDP | crypto.CapMultipath | crypto.CapDatagrams,
		Conn: session.ConnConfig{
			SendBuffer:    65536,
			ProbeInterval: cfg.ProbeInterval,
			DeadAfter:     max(4*cfg.ProbeInterval, 2*time.Second),
			ResumeTimeout: 5 * time.Second,
		},
	}, conn, meta)
	if err != nil {
		return classifyNoiseErr(res, err)
	}
	defer func() { _ = s.Close() }()

	res.NoiseMS = ms(time.Since(t1))
	res.SessionVersion = s.Version()
	measureSession(ctx, s, cfg.ProbeDuration, &res)
	res.OK = true
	res.Status = "ok"
	res.Score = scoreResult(res)
	return res
}

func measureSession(ctx context.Context, s session.PeerSession, dur time.Duration, res *Result) {
	deadline := time.NewTimer(dur)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()

	for {
		select {
		case <-ctx.Done():
			readStats(s, res)
			return
		case <-s.Done():
			readStats(s, res)
			return
		case <-deadline.C:
			readStats(s, res)
			return
		case <-tick.C:
			readStats(s, res)
		}
	}
}

func readStats(s session.PeerSession, res *Result) {
	st := s.Stats()
	if len(st.Paths) == 0 {
		return
	}
	p := st.Paths[0]
	if p.RTT > 0 {
		res.RTTMS = ms(p.RTT)
	} else {
		res.RTTMS = res.NoiseMS
	}
	res.JitterMS = ms(p.RTTVar)
	res.Loss = p.Loss
}

func scoreResult(r Result) float64 {
	rtt := r.RTTMS
	if rtt <= 0 {
		rtt = r.NoiseMS
	}
	score := rtt + 2*r.JitterMS + 500*r.Loss
	if r.SessionVersion >= 2 {
		score -= 2
	}
	if r.Datagram {
		score -= 1
	}
	return max(0, score)
}

func ms(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000.0
}

func failedResult(jb job, status string, err error) Result {
	res := Result{
		Peer:      string(jb.peer),
		Transport: jb.cand.Transport,
		Remote:    jb.cand.Remote.String(),
		Status:    status,
	}
	if jb.cand.Local.IsValid() {
		res.Local = jb.cand.Local.String()
	}
	if err != nil {
		res.Error = err.Error()
	}
	return res
}

func classifyDialErr(res Result, err error) Result {
	res.Error = err.Error()
	var ne net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()):
		res.Status = "dial_timeout"
		if res.Transport == "http2" || res.Transport == "https" || res.Transport == "tls" || res.Transport == "ws" || res.Transport == "grpc" {
			res.Hint = "try setting frag_bytes = 24 or check firewall/SNI"
		} else {
			res.Hint = "check firewall, port_range, or reverse direction"
		}
	case errors.Is(err, syscall.ECONNREFUSED):
		res.Status = "dial_refused"
		res.Hint = "peer listener is not running on this port"
	default:
		res.Status = "dial_error"
		if strings.Contains(res.Error, "tls") {
			res.Hint = "check sni, fingerprint, or frag_bytes"
		}
	}
	return res
}

func classifyNoiseErr(res Result, err error) Result {
	res.Error = err.Error()
	switch {
	case errors.Is(err, crypto.ErrUnknownPeer):
		res.Status = "noise_unknown_peer"
		res.Hint = "this node's public_key is not configured on the peer"
	case errors.Is(err, crypto.ErrRejected):
		res.Status = "noise_rejected"
		res.Hint = "peer rejected the handshake (check node id / version)"
	case errors.Is(err, crypto.ErrReplay):
		res.Status = "noise_replay"
		res.Hint = "clock skew > 60s between nodes; sync NTP"
	case errors.Is(err, context.DeadlineExceeded):
		res.Status = "noise_timeout"
		res.Hint = fmt.Sprintf("transport %s connected but Noise handshake timed out (possible DPI drop or wrong mask)", res.Transport)
	default:
		res.Status = "handshake_error"
		res.Hint = "verify peer public_key and transport options (e.g. udp mask)"
	}
	return res
}

// TrialStats describes observed carrier performance.
func TrialStats(ctx context.Context, s session.PeerSession, handshake time.Duration) Result {
	r := Result{NoiseMS: ms(handshake)}
	measureSession(ctx, s, 800*time.Millisecond, &r)
	return r
}

// TrialError identifies a carrier trial failure.
func TrialError(name string, err error, handshake bool) string {
	r := Result{Transport: name}
	if handshake {
		return classifyNoiseErr(r, err).Status
	}
	return classifyDialErr(r, err).Status
}
