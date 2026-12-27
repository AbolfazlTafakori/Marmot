package api

import (
	"net/http"

	"marmot/internal/store"
)

type consoleResources struct {
	CPU     float64  `json:"cpuPct"`
	Memory  float64  `json:"memPct"`
	DiskPct *float64 `json:"diskPct,omitempty"`
	Role    string   `json:"role"`
	In      uint64   `json:"bytesIn"`
	Out     uint64   `json:"bytesOut"`
}

func (s *Server) resources() *consoleResources {
	st := s.cfg.Node.Snapshot()
	hm := sampleHostMetrics()
	v := &consoleResources{CPU: hm.CPUPct, Memory: hm.MemPct, DiskPct: diskPercent(s.cfg.ConfigPath), Role: st.Role}
	for _, p := range st.Peers {
		v.In += p.BytesRecv
		v.Out += p.BytesSent
	}
	return v
}
func (s *Server) consoleResources(w http.ResponseWriter, _ *http.Request, _ *authCtx) {
	writeJSON(w, 200, s.resources())
}

// Keep sender baselines separate from per-path counters. A new baseline is
// established after a stale interval so the next bucket excludes that gap.
func fleetSamples(nodes []fleetView, prev, next map[consoleLane]consoleTotals) []store.TrafficSample {
	rows := make([]store.TrafficSample, 0, len(nodes)*2)
	for _, n := range nodes {
		if n.Report == nil {
			continue
		}
		scope := "console:node:" + n.ID
		ready := int64(0)
		if n.State == "fresh" && n.Report.Running {
			ready = 1
		}
		rows = append(rows, store.TrafficSample{Scope: scope + ":ready", BytesIn: ready, BytesOut: 1})
		v := n.Report.Resources
		if ready == 0 || v == nil || v.In > 1<<62 || v.Out > 1<<62 {
			continue
		}
		k := consoleLane{session: "fleet", peer: n.ID}
		count := consoleTotals{int64(v.In), int64(v.Out)}
		if old, ok := prev[k]; ok && count[0] >= old[0] && count[1] >= old[1] {
			rows = append(rows, store.TrafficSample{Scope: scope, BytesIn: delta(old[0], count[0]), BytesOut: delta(old[1], count[1])})
		}
		next[k] = count
	}
	return rows
}
