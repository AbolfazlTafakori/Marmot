package scheduler

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"marmot/internal/core"
)

func TestPhase06NormalizedCostAndEffectiveWeight(t *testing.T) {
	prof := DefaultCostProfile()

	unknown := Candidate{Peer: "unk", Weight: 10, RTT: 0, Unknown: true}
	fast := Candidate{Peer: "fast", Weight: 10, RTT: 20 * time.Millisecond, Jitter: 2 * time.Millisecond, Loss: 0.001, QueueDelay: 5 * time.Millisecond}
	slow := Candidate{Peer: "slow", Weight: 10, RTT: 250 * time.Millisecond, Jitter: 40 * time.Millisecond, Loss: 0.05, QueueDelay: 80 * time.Millisecond}
	outlier := Candidate{Peer: "out", Weight: 10, RTT: 50 * time.Second, Jitter: 10 * time.Second, Loss: 1.0, QueueDelay: 30 * time.Second}
	zeroWeight := Candidate{Peer: "zero", Weight: 0, RTT: 5 * time.Millisecond}

	cUnk := NormalizedCost(unknown, prof)
	cFast := NormalizedCost(fast, prof)
	cSlow := NormalizedCost(slow, prof)
	cOut := NormalizedCost(outlier, prof)

	if cUnk <= cFast {
		t.Fatalf("unknown RTT must never beat a fast known candidate: unk=%f fast=%f", cUnk, cFast)
	}
	if !(cFast < cSlow && cSlow <= cOut) {
		t.Fatalf("expected fast < slow <= outlier cost, got fast=%f slow=%f out=%f", cFast, cSlow, cOut)
	}
	if cOut > prof.MaxNormalized+0.001 {
		t.Fatalf("outlier cost must be capped by MaxNormalized (%f), got %f", prof.MaxNormalized, cOut)
	}

	if ew := EffectiveWeight(zeroWeight); ew != 0 {
		t.Fatalf("weight=0 must stay 0 (never bumped to 1), got %f", ew)
	}
	if ewUnk, ewKnown := EffectiveWeight(unknown), EffectiveWeight(fast); ewUnk >= ewKnown {
		t.Fatalf("unknown member must receive bounded trial weight < known: unk=%f known=%f", ewUnk, ewKnown)
	}
}

func TestPhase06Hysteresis15PercentThreeSamplesAndInstantHardOutage(t *testing.T) {
	sel := NewHysteresisSelector()

	// Initial pick: e1 (40ms) beats e2 (60ms).
	e1 := Candidate{Peer: "e1", Weight: 10, RTT: 40 * time.Millisecond}
	e2 := Candidate{Peer: "e2", Weight: 10, RTT: 60 * time.Millisecond}
	if got := sel.Select([]Candidate{e1, e2}); got != "e1" {
		t.Fatalf("initial pick = %q, want e1", got)
	}

	// Sub-15% improvement (e2 = 36ms vs e1 = 40ms -> 10% better): must NOT switch even after 5 ticks.
	e2Small := Candidate{Peer: "e2", Weight: 10, RTT: 36 * time.Millisecond}
	for i := range 5 {
		if got := sel.Select([]Candidate{e1, e2Small}); got != "e1" {
			t.Fatalf("tick %d: sub-15%% improvement flapped to %q", i, got)
		}
	}

	// >=15% improvement (e2 = 20ms vs e1 = 40ms -> 50% better): must hold for samples 1 & 2, switch on sample 3.
	e2Big := Candidate{Peer: "e2", Weight: 10, RTT: 20 * time.Millisecond}
	if got := sel.Select([]Candidate{e1, e2Big}); got != "e1" {
		t.Fatalf("sample 1 switched prematurely to %q", got)
	}
	if got := sel.Select([]Candidate{e1, e2Big}); got != "e1" {
		t.Fatalf("sample 2 switched prematurely to %q", got)
	}
	if got := sel.Select([]Candidate{e1, e2Big}); got != "e2" {
		t.Fatalf("sample 3 = %q, want e2", got)
	}

	// Hard outage of current primary (e2 Unready): must switch IMMEDIATELY on sample 1.
	e2Down := Candidate{Peer: "e2", Weight: 10, RTT: 20 * time.Millisecond, Unready: true}
	if got := sel.Select([]Candidate{e1, e2Down}); got != "e1" {
		t.Fatalf("hard outage did not fail over immediately: got %q, want e1", got)
	}
}

func TestPhase06ServiceHealthCircuitBreakerAndIsolation(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	tracker := NewServiceHealthTracker(ServiceHealthConfig{
		FailureThreshold: 3,
		BaseCooldown:     2 * time.Second,
		MaxCooldown:      10 * time.Second,
		HalfOpenProbes:   1,
		SampleTTL:        1 * time.Minute,
		Now:              func() time.Time { return now },
		JitterFrac:       func() float64 { return 0.1 }, // +10% deterministic jitter
	})

	svcA := ServiceKey{TunnelID: "tun-1", PeerID: "e1", Service: "tcp:127.0.0.1:8080"}
	svcB := ServiceKey{TunnelID: "tun-1", PeerID: "e1", Service: "tcp:127.0.0.1:9090"}

	// Unknown initially.
	allow, _, unk := tracker.Allow(svcA)
	if !allow || !unk {
		t.Fatalf("expected unknown allowed initially: allow=%v unk=%v", allow, unk)
	}

	// Service B succeeds and stays healthy throughout.
	tracker.RecordSuccess(svcB)

	// Gradual degradation of service A: 2 failures -> degraded, still allowed with hf=0.5.
	tracker.RecordFailure(svcA, false)
	tracker.RecordFailure(svcA, false)
	if st := tracker.State(svcA); st != HealthDegraded {
		t.Fatalf("state after 2 failures = %v, want Degraded", st)
	}
	allow, hf, _ := tracker.Allow(svcA)
	if !allow || hf != 0.5 {
		t.Fatalf("degraded allow=%v hf=%f, want true/0.5", allow, hf)
	}

	// 3rd failure opens breaker for BaseCooldown*(1+0.1) = 2.2s.
	tracker.RecordFailure(svcA, false)
	if st := tracker.State(svcA); st != HealthOpen {
		t.Fatalf("state after 3rd failure = %v, want Open", st)
	}
	if allow, _, _ := tracker.Allow(svcA); allow {
		t.Fatal("open breaker must reject before cooldown")
	}

	// Per-service isolation: service B on the exact same peer must remain Healthy!
	if st := tracker.State(svcB); st != HealthHealthy {
		t.Fatalf("svcB on same peer was poisoned: state=%v", st)
	}
	if allow, hf, _ := tracker.Allow(svcB); !allow || hf != 1.0 {
		t.Fatalf("svcB should remain allowed/1.0, got allow=%v hf=%f", allow, hf)
	}

	// Advance past 2.2s cooldown -> HalfOpen admits exactly 1 probe.
	now = now.Add(2300 * time.Millisecond)
	allow1, _, _ := tracker.Allow(svcA)
	allow2, _, _ := tracker.Allow(svcA)
	if !allow1 || allow2 {
		t.Fatalf("half-open probe cap failed: allow1=%v allow2=%v", allow1, allow2)
	}

	// Failed half-open probe re-opens with exponential backoff (4s * 1.1 = 4.4s).
	tracker.RecordFailure(svcA, false)
	now = now.Add(3 * time.Second)
	if allow, _, _ := tracker.Allow(svcA); allow {
		t.Fatal("expected exponential backoff (4.4s) to keep breaker open at +3s")
	}

	// Advance past 4.4s -> probe succeeds -> Healthy!
	now = now.Add(2 * time.Second)
	if allow, _, _ := tracker.Allow(svcA); !allow {
		t.Fatal("expected half-open probe after backoff")
	}
	tracker.RecordSuccess(svcA)
	if st := tracker.State(svcA); st != HealthHealthy {
		t.Fatalf("state after recovery = %v, want Healthy", st)
	}

	// PurgeTunnel cleans up all records for churned tunnels.
	tracker.PurgeTunnel("tun-1")
	if got := tracker.Len(); got != 0 {
		t.Fatalf("expected 0 records after PurgeTunnel, got %d", got)
	}
}

func TestPhase06TenThousandConnectionsOneToThreeWeightRatio(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 99))
	p := &Picker{IntN: rng.IntN}
	cands := []Candidate{
		{Peer: "e1", Weight: 10, Priority: 2, RTT: 30 * time.Millisecond},
		{Peer: "e2", Weight: 30, Priority: 1, RTT: 50 * time.Millisecond},
	}

	const N = 10000
	counts := map[core.NodeID]int{}
	for range N {
		ord := p.OrderWithPolicy(PolicyBalanced, core.ClassTunneled, cands)
		if len(ord) != 2 {
			t.Fatalf("expected 2 candidates, got %d", len(ord))
		}
		counts[cands[ord[0]].Peer]++
	}
	share1 := float64(counts["e1"]) / N
	share2 := float64(counts["e2"]) / N
	// Requirement: 1:3 ratio (25% vs 75%) within ±3 percentage points.
	if math.Abs(share1-0.25) > 0.03 || math.Abs(share2-0.75) > 0.03 {
		t.Fatalf("1:3 weight ratio out of ±3pp tolerance: e1=%.4f e2=%.4f", share1, share2)
	}

	// Failover policy picks lower Priority value first (e2 has Priority=1 < e1 Priority=2).
	fOrd := p.OrderWithPolicy(PolicyFailover, core.ClassTunneled, cands)
	if cands[fOrd[0]].Peer != "e2" {
		t.Fatalf("PolicyFailover picked %q, want e2 (priority 1)", cands[fOrd[0]].Peer)
	}

	// LowLatency policy picks lower RTT/cost first (e1 has 30ms < e2 50ms).
	lOrd := p.OrderWithPolicy(PolicyLowLatency, core.ClassTunneled, cands)
	if cands[lOrd[0]].Peer != "e1" {
		t.Fatalf("PolicyLowLatency picked %q, want e1 (30ms)", cands[lOrd[0]].Peer)
	}
}
