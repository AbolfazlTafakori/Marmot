package controller

import (
	"math"

	"marmot/internal/core"
)

// Membership isolates a peer’s health and routing preferences within a tunnel.
type Membership struct{ Tunnel, Peer core.NodeID }

// health rates each peer from its best path: loss lowers it, and a peer
// reachable only through relays counts half.
func (c *Controller) health(paths []PathSample) map[Membership]float64 {
	type agg struct {
		bestLoss float64
		direct   bool
		any      bool
	}
	peers := map[Membership]*agg{}
	for i := range paths {
		p := &paths[i]
		key := Membership{Tunnel: p.Tunnel, Peer: p.Peer}
		a := peers[key]
		if a == nil {
			a = &agg{bestLoss: 1}
			peers[key] = a
		}
		a.any = true
		a.bestLoss = math.Min(a.bestLoss, c.paths[pathKey{p.Session, p.PathID}].loss)
		if !p.Relayed {
			a.direct = true
		}
	}
	out := make(map[Membership]float64, len(peers))
	for id, a := range peers {
		h := 1 - 2*a.bestLoss
		if !a.direct {
			h /= 2
		}
		out[id] = math.Max(math.Min(h, 1), minHealth)
	}
	return out
}
