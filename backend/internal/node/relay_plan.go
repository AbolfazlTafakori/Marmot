package node

import (
	"cmp"
	"container/heap"
	"slices"

	"marmot/internal/core"
)

// RelayEdge describes a directed, non-negative cost link between two nodes in
// the relay graph, annotated with its failure domain (e.g. datacenter / ASN).
type RelayEdge struct {
	From          core.NodeID
	To            core.NodeID
	Cost          float64 // must be >= 0
	FailureDomain string
	AllowTransit  bool // whether To permits transit onward
}

// PlannedRoute is one loop-free path from origin to target (excluding origin,
// ending with target).
type PlannedRoute struct {
	Hops           []core.NodeID // [R1, ..., target]
	TotalCost      float64
	FailureDomains []string
}

type pqItem struct {
	node    core.NodeID
	cost    float64
	hops    []core.NodeID
	domains []string
}

type routePQ []pqItem

func (q routePQ) Len() int { return len(q) }
func (q routePQ) Less(i, j int) bool {
	if q[i].cost != q[j].cost {
		return q[i].cost < q[j].cost
	}
	return len(q[i].hops) < len(q[j].hops)
}
func (q routePQ) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *routePQ) Push(x any)   { *q = append(*q, x.(pqItem)) }
func (q *routePQ) Pop() any {
	old := *q
	it := old[len(old)-1]
	*q = old[:len(old)-1]
	return it
}

// PlanRelayRoutes computes up to maxRoutes loop-free shortest paths from
// origin to target with at most maxHops hops using non-negative Dijkstra.
// Backup routes penalize shared intermediate nodes and shared failure domains
// so diverse backup paths are preferred ahead of shared-fate alternatives.
func PlanRelayRoutes(origin, target core.NodeID, edges []RelayEdge, maxHops, maxRoutes int) []PlannedRoute {
	if origin == "" || target == "" || origin == target || maxHops <= 0 || maxRoutes <= 0 {
		return nil
	}
	adj := make(map[core.NodeID][]RelayEdge)
	for _, e := range edges {
		if e.Cost < 0 || e.From == e.To {
			continue
		}
		adj[e.From] = append(adj[e.From], e)
	}
	for k := range adj {
		slices.SortFunc(adj[k], func(a, b RelayEdge) int {
			if c := cmp.Compare(a.Cost, b.Cost); c != 0 {
				return c
			}
			return cmp.Compare(a.To, b.To)
		})
	}

	var results []PlannedRoute
	usedIntermediates := map[core.NodeID]bool{}
	usedDomains := map[string]bool{}

	for len(results) < maxRoutes {
		best, ok := shortestDiverseRoute(origin, target, adj, maxHops, results, usedIntermediates, usedDomains)
		if !ok {
			break
		}
		results = append(results, best)
		for i := 0; i < len(best.Hops)-1; i++ {
			usedIntermediates[best.Hops[i]] = true
		}
		for _, d := range best.FailureDomains {
			if d != "" {
				usedDomains[d] = true
			}
		}
	}
	return results
}

func shortestDiverseRoute(
	origin, target core.NodeID,
	adj map[core.NodeID][]RelayEdge,
	maxHops int,
	existing []PlannedRoute,
	usedIntermediates map[core.NodeID]bool,
	usedDomains map[string]bool,
) (PlannedRoute, bool) {
	pq := &routePQ{{node: origin, cost: 0}}
	heap.Init(pq)

	for pq.Len() > 0 {
		cur := heap.Pop(pq).(pqItem)
		if cur.node == target && len(cur.hops) > 0 {
			if routeExists(existing, cur.hops) {
				continue
			}
			return PlannedRoute{
				Hops:           cur.hops,
				TotalCost:      cur.cost,
				FailureDomains: cur.domains,
			}, true
		}
		if len(cur.hops) >= maxHops {
			continue
		}
		for _, e := range adj[cur.node] {
			if e.To == origin || slices.Contains(cur.hops, e.To) {
				continue // loop / origin return
			}
			// Intermediate hops must allow transit; final target does not need AllowTransit.
			if e.To != target && !e.AllowTransit {
				continue
			}
			stepCost := e.Cost
			if e.To != target && usedIntermediates[e.To] {
				stepCost += 1000 // strongly prefer disjoint intermediate relay
			}
			if e.FailureDomain != "" && usedDomains[e.FailureDomain] {
				stepCost += 100 // prefer disjoint failure domain
			}
			nextHops := append(slices.Clone(cur.hops), e.To)
			nextDomains := slices.Clone(cur.domains)
			if e.FailureDomain != "" && !slices.Contains(nextDomains, e.FailureDomain) {
				nextDomains = append(nextDomains, e.FailureDomain)
			}
			heap.Push(pq, pqItem{
				node:    e.To,
				cost:    cur.cost + stepCost,
				hops:    nextHops,
				domains: nextDomains,
			})
		}
	}
	return PlannedRoute{}, false
}

func routeExists(existing []PlannedRoute, hops []core.NodeID) bool {
	for i := range existing {
		if slices.Equal(existing[i].Hops, hops) {
			return true
		}
	}
	return false
}
