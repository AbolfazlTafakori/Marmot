package scheduler

import (
	"math"
	"sync"
	"time"

	"marmot/internal/core"
)

// Policy controls how eligible candidates are ordered for new connections.
type Policy string

const (
	// PolicyBalanced spreads load proportionally to EffectiveWeight.
	PolicyBalanced Policy = "balanced"
	// PolicyFailover prefers the lowest Priority value (warm-standby tiers),
	// falling back to lower-priority members only when higher-priority ones
	// are unhealthy or ineligible.
	PolicyFailover Policy = "failover"
	// PolicyLowLatency selects the lowest normalized delivery cost (RTT,
	// jitter, loss, queue delay) with hysteresis support.
	PolicyLowLatency Policy = "low_latency"
)

// CostProfile defines the target normalization scales and weights used to
// compute NormalizedCost so RTT, jitter, loss (0..1), and queue delay are
// never summed as raw incompatible units.
type CostProfile struct {
	TargetRTT        time.Duration
	TargetJitter     time.Duration
	TargetLoss       float64 // fraction in (0, 1], e.g. 0.02 for 2%
	TargetQueueDelay time.Duration

	WeightRTT        float64
	WeightJitter     float64
	WeightLoss       float64
	WeightQueueDelay float64

	// MaxNormalized caps individual normalized metrics to bound outlier impact.
	MaxNormalized float64
	// UnknownPenalty is the cost assigned to candidates with zero samples or
	// unknown RTT so an unmeasured candidate is never mistaken for 0ms optimal.
	UnknownPenalty float64
}

// DefaultCostProfile returns a balanced cost profile suitable for general
// tunnel traffic.
func DefaultCostProfile() CostProfile {
	return CostProfile{
		TargetRTT:        100 * time.Millisecond,
		TargetJitter:     25 * time.Millisecond,
		TargetLoss:       0.02,
		TargetQueueDelay: 50 * time.Millisecond,
		WeightRTT:        0.45,
		WeightJitter:     0.20,
		WeightLoss:       0.25,
		WeightQueueDelay: 0.10,
		MaxNormalized:    4.0,
		UnknownPenalty:   2.5,
	}
}

func clampNorm(val, target, maxNorm float64) float64 {
	if target <= 0 || val <= 0 {
		return 0
	}
	n := val / target
	if n > maxNorm {
		return maxNorm
	}
	return n
}

// NormalizedCost computes sum(weight_i * normalized_metric_i) for c.
// Unknown RTT (RTT <= 0) never scores 0 (best); it receives profile.UnknownPenalty.
func NormalizedCost(c Candidate, p CostProfile) float64 {
	if p.MaxNormalized <= 0 {
		p = DefaultCostProfile()
	}
	if c.RTT <= 0 {
		return p.UnknownPenalty
	}
	nRTT := clampNorm(float64(c.RTT), float64(p.TargetRTT), p.MaxNormalized)
	nJitter := clampNorm(float64(c.Jitter), float64(p.TargetJitter), p.MaxNormalized)
	loss := c.Loss
	if loss < 0 {
		loss = 0
	}
	if loss > 1 {
		loss = 1
	}
	nLoss := clampNorm(loss, p.TargetLoss, p.MaxNormalized)
	nQueue := clampNorm(float64(c.QueueDelay), float64(p.TargetQueueDelay), p.MaxNormalized)

	cost := p.WeightRTT*nRTT + p.WeightJitter*nJitter + p.WeightLoss*nLoss + p.WeightQueueDelay*nQueue
	if cost < 0.0001 {
		cost = 0.0001
	}
	return cost
}

// EffectiveWeight computes configured_weight * health_factor * available_capacity_factor.
// A configured weight <= 0 always yields 0 (never bumped back to 1).
// Members with Unknown=true (no observations yet) receive a bounded trial share (25%).
func EffectiveWeight(c Candidate) float64 {
	if !c.Eligible() {
		return 0
	}
	hf := c.HealthFactor
	if hf == 0 {
		hf = 1.0
	}
	if hf < 0 {
		return 0
	}
	if hf > 1 {
		hf = 1
	}
	cf := c.AvailCapacityFactor
	if cf == 0 {
		cf = 1.0
	}
	if cf < 0 {
		return 0
	}
	if cf > 1 {
		cf = 1
	}
	w := float64(c.Weight) * hf * cf
	if c.Unknown {
		w *= 0.25
	}
	if w < 0 {
		return 0
	}
	return w
}

// HysteresisSelector stabilizes primary candidate selection for a group so
// closely-scored candidates do not flap. A challenger replaces the current
// primary only when its cost improves by at least MinImproveFrac (default 15%)
// for RequiredSamples consecutive evaluations (default 3). Hard outages
// (current primary missing or ineligible) switch immediately.
type HysteresisSelector struct {
	MinImproveFrac  float64
	RequiredSamples int
	Profile         CostProfile

	mu         sync.Mutex
	primary    core.NodeID
	challenger core.NodeID
	streak     int
}

// NewHysteresisSelector creates a selector with the standard 15% / 3-sample rule.
func NewHysteresisSelector() *HysteresisSelector {
	return &HysteresisSelector{
		MinImproveFrac:  0.15,
		RequiredSamples: 3,
		Profile:         DefaultCostProfile(),
	}
}

// Select evaluates cands and returns the selected primary peer ID (or "" if none eligible).
func (h *HysteresisSelector) Select(cands []Candidate) core.NodeID {
	h.mu.Lock()
	defer h.mu.Unlock()

	improveFrac := h.MinImproveFrac
	if improveFrac <= 0 {
		improveFrac = 0.15
	}
	req := h.RequiredSamples
	if req <= 0 {
		req = 3
	}

	var bestPeer core.NodeID
	bestCost := math.Inf(1)
	curLive := false
	curCost := math.Inf(1)

	for i := range cands {
		c := cands[i]
		if !c.Eligible() {
			continue
		}
		cost := NormalizedCost(c, h.Profile)
		if c.Peer == h.primary {
			curLive = true
			curCost = cost
		}
		if cost < bestCost || (cost == bestCost && (bestPeer == "" || c.Peer < bestPeer)) {
			bestCost = cost
			bestPeer = c.Peer
		}
	}

	if bestPeer == "" {
		h.primary = ""
		h.challenger = ""
		h.streak = 0
		return ""
	}

	// Hard outage or first selection: switch immediately without waiting.
	if h.primary == "" || !curLive {
		h.primary = bestPeer
		h.challenger = ""
		h.streak = 0
		return h.primary
	}

	if bestPeer == h.primary {
		h.challenger = ""
		h.streak = 0
		return h.primary
	}

	// Require >= improveFrac cost improvement for req consecutive samples.
	if bestCost <= curCost*(1.0-improveFrac) {
		if h.challenger != bestPeer {
			h.challenger = bestPeer
			h.streak = 1
		} else {
			h.streak++
		}
		if h.streak >= req {
			h.primary = bestPeer
			h.challenger = ""
			h.streak = 0
		}
	} else {
		h.challenger = ""
		h.streak = 0
	}
	return h.primary
}

// HealthState describes the health level of a service endpoint on a peer.
type HealthState int

// Service health circuit-breaker states.
const (
	HealthUnknown HealthState = iota
	HealthHealthy
	HealthDegraded
	HealthOpen
	HealthHalfOpen
)

// ServiceKey uniquely scopes service-level health to (tunnel, peer, service).
type ServiceKey struct {
	TunnelID core.NodeID
	PeerID   core.NodeID
	Service  string
}

// ServiceHealthConfig tunes the 3-level service circuit breaker and decay.
type ServiceHealthConfig struct {
	FailureThreshold int           // consecutive failures to open breaker (default 3)
	BaseCooldown     time.Duration // initial open duration (default 2s)
	MaxCooldown      time.Duration // capped exponential backoff (default 60s)
	HalfOpenProbes   int           // max concurrent probes in half-open (default 1)
	SampleTTL        time.Duration // decay stale samples back toward unknown (default 5m)
	Now              func() time.Time
	JitterFrac       func() float64 // optional [0, 0.25] jitter multiplier
}

type serviceRecord struct {
	generation      uint64
	state           HealthState
	consecutiveFail int
	openCount       int
	openUntil       time.Time
	halfOpenActive  int
	lastUpdated     time.Time
	successCount    int
	failureCount    int
}

// ServiceHealthTracker tracks per-service health independently from peer/lane
// health so a single broken backend service on E1 does not poison healthy
// services on the same peer.
type ServiceHealthTracker struct {
	cfg ServiceHealthConfig
	mu  sync.Mutex
	rec map[ServiceKey]*serviceRecord
}

// NewServiceHealthTracker creates a tracker with injectable clock support.
func NewServiceHealthTracker(cfg ServiceHealthConfig) *ServiceHealthTracker {
	if cfg.FailureThreshold <= 0 {
		cfg.FailureThreshold = 3
	}
	if cfg.BaseCooldown <= 0 {
		cfg.BaseCooldown = 2 * time.Second
	}
	if cfg.MaxCooldown <= 0 {
		cfg.MaxCooldown = 60 * time.Second
	}
	if cfg.HalfOpenProbes <= 0 {
		cfg.HalfOpenProbes = 1
	}
	if cfg.SampleTTL <= 0 {
		cfg.SampleTTL = 5 * time.Minute
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &ServiceHealthTracker{
		cfg: cfg,
		rec: make(map[ServiceKey]*serviceRecord),
	}
}

// Allow reports whether a new attempt to key should proceed, returning its
// health factor (0..1) and whether the member is still unknown.
// If the breaker is in Open state and cooldown has elapsed, it transitions to
// HalfOpen and admits up to HalfOpenProbes probes.
func (t *ServiceHealthTracker) Allow(key ServiceKey) (bool, float64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.inspectLocked(key, true)
}

// Preview reads availability for ranking without claiming a recovery probe.
func (t *ServiceHealthTracker) Preview(key ServiceKey) (bool, float64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.inspectLocked(key, false)
}

// Reserve admits the chosen attempt. Abandon releases only its own probe
// if cancellation or an ambiguous reply gives no service health observation.
func (t *ServiceHealthTracker) Reserve(key ServiceKey) (bool, func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	allowed, _, _ := t.inspectLocked(key, true)
	rec := t.rec[key]
	if !allowed || rec == nil || rec.state != HealthHalfOpen {
		return allowed, nil
	}
	generation := rec.generation
	return true, sync.OnceFunc(func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.rec[key] == rec && rec.state == HealthHalfOpen && rec.generation == generation && rec.halfOpenActive > 0 {
			rec.halfOpenActive--
		}
	})
}

func (t *ServiceHealthTracker) inspectLocked(key ServiceKey, reserve bool) (bool, float64, bool) {

	now := t.cfg.Now()
	r, ok := t.rec[key]
	if !ok {
		return true, 1.0, true
	}
	// Decay stale observations back toward unknown.
	if r.state != HealthOpen && now.Sub(r.lastUpdated) > t.cfg.SampleTTL {
		delete(t.rec, key)
		return true, 1.0, true
	}

	switch r.state {
	case HealthOpen:
		if now.Before(r.openUntil) {
			return false, 0, false
		}
		if !reserve {
			return true, 0.25, false
		}
		r.generation++
		r.state = HealthHalfOpen
		r.halfOpenActive = 1
		r.lastUpdated = now
		return true, 0.25, false
	case HealthHalfOpen:
		if r.halfOpenActive >= t.cfg.HalfOpenProbes {
			return false, 0, false
		}
		if !reserve {
			return true, 0.25, false
		}
		r.halfOpenActive++
		r.lastUpdated = now
		return true, 0.25, false
	case HealthDegraded:
		return true, 0.5, false
	case HealthHealthy:
		return true, 1.0, false
	default:
		return true, 1.0, true
	}
}

// RecordSuccess marks a real successful connection to key, closing any half-open
// or degraded state and resetting exponential backoff.
func (t *ServiceHealthTracker) RecordSuccess(key ServiceKey) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.cfg.Now()
	r := t.ensure(key, now)
	r.state = HealthHealthy
	r.consecutiveFail = 0
	r.openCount = 0
	r.halfOpenActive = 0
	r.successCount++
	r.lastUpdated = now
}

// RecordFailure records a real service failure (e.g. ReplyRefused / timeout).
// When hardOutage is true or consecutive failures reach FailureThreshold, the
// breaker opens immediately with capped exponential backoff + optional jitter.
func (t *ServiceHealthTracker) RecordFailure(key ServiceKey, hardOutage bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.cfg.Now()
	r := t.ensure(key, now)
	r.failureCount++
	r.consecutiveFail++
	if r.halfOpenActive > 0 {
		r.halfOpenActive--
	}
	r.lastUpdated = now

	if hardOutage || r.state == HealthHalfOpen || r.consecutiveFail >= t.cfg.FailureThreshold {
		r.state = HealthOpen
		r.openCount++
		shift := r.openCount - 1
		if shift > 10 {
			shift = 10
		}
		cd := t.cfg.BaseCooldown << shift
		if cd > t.cfg.MaxCooldown || cd <= 0 {
			cd = t.cfg.MaxCooldown
		}
		if t.cfg.JitterFrac != nil {
			jf := t.cfg.JitterFrac()
			if jf > 0 && jf <= 0.5 {
				cd += time.Duration(float64(cd) * jf)
			}
		}
		r.openUntil = now.Add(cd)
		return
	}
	r.state = HealthDegraded
}

// State returns the current HealthState of key.
func (t *ServiceHealthTracker) State(key ServiceKey) HealthState {
	t.mu.Lock()
	defer t.mu.Unlock()
	r, ok := t.rec[key]
	if !ok {
		return HealthUnknown
	}
	if r.state == HealthOpen && !t.cfg.Now().Before(r.openUntil) {
		return HealthHalfOpen
	}
	return r.state
}

// PurgeTunnel removes all breaker state owned by tunnelID so churned tunnels
// never leak memory.
func (t *ServiceHealthTracker) PurgeTunnel(tunnelID core.NodeID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k := range t.rec {
		if k.TunnelID == tunnelID {
			delete(t.rec, k)
		}
	}
}

// Len returns the number of tracked service keys (used for bounded-cardinality tests).
func (t *ServiceHealthTracker) Len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.rec)
}

func (t *ServiceHealthTracker) ensure(key ServiceKey, now time.Time) *serviceRecord {
	r, ok := t.rec[key]
	if !ok {
		r = &serviceRecord{state: HealthUnknown, lastUpdated: now}
		t.rec[key] = r
	}
	return r
}
