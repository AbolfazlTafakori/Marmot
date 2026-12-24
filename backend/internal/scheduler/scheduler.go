// Package scheduler decides which peer session carries a new stream
// (ARCHITECTURE §9.2). It is pure: it orders candidates and never touches
// a socket, so the policy is tested without a network.
//
// With session v1 a stream runs on one session, so the scheduler chooses
// among peers; the session keeps the stream alive across path failures.
// VIP duplication over two paths needs the multipath session v2 and
// arrives with it in Phase 3.
package scheduler

import (
	"cmp"
	"math/rand/v2"
	"slices"
	"time"

	"marmot/internal/core"
)

// Candidate is one peer that could carry a stream, with what the node
// knows of its session. Readiness, path type, authorization, capacity, and
// drain state are independent fields so an unready direct session is never
// disguised as relayed or picked ahead of a healthy alternative.
type Candidate struct {
	AwaitingProgress    bool // lost a lane and still waiting for a fresh ACK
	Demoted             bool // failed recently and has not proved itself again
	Peer                core.NodeID
	Weight              int           // configured peer weight; <= 0 excludes candidate
	Priority            int           // lower value = higher priority in PolicyFailover
	RTT                 time.Duration // of the session's active path; 0 = unknown
	Jitter              time.Duration // smoothed RTT variation
	Loss                float64       // packet loss fraction [0, 1]
	QueueDelay          time.Duration // estimated send queue delay
	HealthFactor        float64       // [0, 1]; 0 defaults to 1.0 unless Unknown/Denied
	AvailCapacityFactor float64       // [0, 1]; 0 defaults to 1.0
	Unknown             bool          // no observations yet; gets bounded trial weight
	Relayed             bool          // the session runs only through a relay node
	Streams             int           // streams open on the session now
	Unready             bool          // session has no sendable path right now
	Draining            bool          // session or member is draining
	Denied              bool          // policy or authorization excludes candidate
	OverCap             bool          // quota or capacity is exhausted
}

// Eligible reports whether c may be chosen for a new stream.
func (c Candidate) Eligible() bool {
	return !c.Unready && !c.Draining && !c.Denied && !c.OverCap && c.Weight > 0
}

// Picker orders candidates. Its random source may be replaced in tests.
type Picker struct {
	IntN func(n int) int
}

// New returns a picker with a non-deterministic random source.
func New() *Picker {
	return &Picker{IntN: rand.IntN} // load spreading, not a secret
}

// Order returns the indexes of cands in the order they should be tried.
// Direct sessions always come before relayed ones, which cost another
// node's bandwidth and add a hop. Within each tier:
//   - tunneled: weighted random by peer weight, without replacement, so
//     load spreads as configured and every peer is a fallback;
//   - vip: lowest RTT first (unknown RTT last), then fewer streams, then
//     higher weight; small, latency-sensitive traffic takes the best path.
func (p *Picker) Order(class core.Class, cands []Candidate) []int {
	if class == core.ClassVIP {
		return p.OrderWithPolicy(PolicyLowLatency, class, cands)
	}
	return p.OrderWithPolicy(PolicyBalanced, class, cands)
}

// OrderWithPolicy orders eligible candidates according to policy while keeping
// direct sessions ahead of relayed ones.
func (p *Picker) OrderWithPolicy(policy Policy, class core.Class, cands []Candidate) []int {
	var direct, relayed []int
	for i := range cands {
		if !cands[i].Eligible() {
			continue
		}
		if cands[i].Relayed {
			relayed = append(relayed, i)
		} else {
			direct = append(direct, i)
		}
	}
	out := make([]int, 0, len(direct)+len(relayed))
	profile := DefaultCostProfile()
	for _, tier := range [][]int{direct, relayed} {
		switch {
		case policy == PolicyFailover:
			out = append(out, byFailover(cands, tier, profile)...)
		case policy == PolicyLowLatency || class == core.ClassVIP:
			out = append(out, byCost(cands, tier, profile)...)
		default:
			out = append(out, p.weighted(cands, tier)...)
		}
	}
	return out
}

func byFailover(cands []Candidate, idx []int, profile CostProfile) []int {
	slices.SortStableFunc(idx, func(a, b int) int {
		ca, cb := &cands[a], &cands[b]
		// Avoid sending an OPEN into a silent lane during the first probe
		// timeout. Preserve the configured order when all paths are probing.
		if ca.AwaitingProgress != cb.AwaitingProgress {
			if ca.AwaitingProgress {
				return 1
			}
			return -1
		}
		if ca.Demoted != cb.Demoted {
			if ca.Demoted {
				return 1
			}
			return -1
		}
		if c := cmp.Compare(ca.Priority, cb.Priority); c != 0 {
			return c
		}
		if c := cmp.Compare(NormalizedCost(*ca, profile), NormalizedCost(*cb, profile)); c != 0 {
			return c
		}
		if c := cmp.Compare(EffectiveWeight(*cb), EffectiveWeight(*ca)); c != 0 {
			return c
		}
		return cmp.Compare(ca.Peer, cb.Peer)
	})
	return idx
}

func byCost(cands []Candidate, idx []int, profile CostProfile) []int {
	slices.SortStableFunc(idx, func(a, b int) int {
		ca, cb := &cands[a], &cands[b]
		if (ca.RTT == 0) != (cb.RTT == 0) {
			if ca.RTT == 0 {
				return 1
			}
			return -1
		}
		if c := cmp.Compare(NormalizedCost(*ca, profile), NormalizedCost(*cb, profile)); c != 0 {
			return c
		}
		if c := cmp.Compare(ca.Streams, cb.Streams); c != 0 {
			return c
		}
		if c := cmp.Compare(EffectiveWeight(*cb), EffectiveWeight(*ca)); c != 0 {
			return c
		}
		return cmp.Compare(ca.Peer, cb.Peer)
	})
	return idx
}

func (p *Picker) weighted(cands []Candidate, idx []int) []int {
	out := make([]int, 0, len(idx))
	rest := slices.Clone(idx)
	// Sort rest deterministically by Peer before weighted sampling so equal
	// RNG draws produce identical order regardless of map iteration order.
	slices.SortStableFunc(rest, func(a, b int) int {
		return cmp.Compare(cands[a].Peer, cands[b].Peer)
	})
	for len(rest) > 0 {
		total := 0
		weights := make([]int, len(rest))
		for j, i := range rest {
			ew := int(EffectiveWeight(cands[i]) * 100)
			if ew < 1 && cands[i].Weight > 0 {
				ew = 1
			}
			weights[j] = ew
			total += ew
		}
		if total <= 0 {
			out = append(out, rest...)
			break
		}
		r := p.IntN(total)
		k := len(rest) - 1
		for j, w := range weights {
			if r < w {
				k = j
				break
			}
			r -= w
		}
		out = append(out, rest[k])
		rest = slices.Delete(rest, k, k+1)
	}
	return out
}
