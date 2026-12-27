package api

import (
	"context"
	"net/http"
	"time"

	"marmot/internal/store"
)

// Each baseline is tied to a specific live path. Removing one lane must
// not cause the other lanes' lifetime counters to be added again.
type consoleLane struct {
	tunnel, peer, session string
	id                    uint64
}
type consoleTotals [2]int64

func (s *Server) sampleConsole(ctx context.Context, prev map[consoleLane]consoleTotals, now time.Time) map[consoleLane]consoleTotals {
	next := make(map[consoleLane]consoleTotals)
	views, _ := s.fleet.views(now)
	rows := fleetSamples(views, prev, next)
	ok := int64(1)
	tunRows := s.cfg.Node.Tunnels()
	for tunIndex := range tunRows {
		tun := &tunRows[tunIndex]
		scope := "console:tunnel:" + tun.ID
		sample := store.TrafficSample{Scope: scope}
		ready := int64(0)
		if tun.Enabled && string(tun.State) == "ready" && !tun.QuotaExceeded {
			ready = 1
		} else if tun.Enabled {
			ok = 0
		}
		for _, mem := range tun.Members {
			for lIndex := range mem.Paths {
				l := &mem.Paths[lIndex]
				k := consoleLane{tun.ID, mem.PeerID, l.Session, l.Path.ID}
				counts := consoleTotals{int64(l.Path.BytesRecv), int64(l.Path.BytesSent)}
				if old, found := prev[k]; found {
					sample.BytesIn += delta(old[0], counts[0])
					sample.BytesOut += delta(old[1], counts[1])
				}
				next[k] = counts
			}
		}
		if tun.Enabled {
			rows = append(rows, store.TrafficSample{Scope: scope + ":ready", BytesIn: ready, BytesOut: 1})
		}
		if sample.BytesIn != 0 || sample.BytesOut != 0 {
			rows = append(rows, sample)
		}
	}
	if !s.cfg.Node.Snapshot().Running {
		ok = 0
	}
	rows = append(rows, store.TrafficSample{Scope: "console:ready", BytesIn: ok, BytesOut: 1})
	if err := s.cfg.Store.AddTraffic(ctx, now.Truncate(time.Minute), rows); err != nil && ctx.Err() == nil {
		s.log.Warn("console telemetry", "err", err)
	}
	return next
}
func (s *Server) consoleSamples(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	prev := s.sampleConsole(ctx, nil, s.now())
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			prev = s.sampleConsole(ctx, prev, now)
		}
	}
}
func (s *Server) consoleHistory(w http.ResponseWriter, r *http.Request, a *authCtx) {
	q := r.URL.Query()
	rg, ok := trafficRanges[q.Get("range")]
	if !ok {
		writeError(w, 400, "bad_range", "choose 1h, 24h, 7d or 30d")
		return
	}
	to := s.now().Truncate(rg.step).Add(rg.step)
	scope := "console"
	points := []trafficPointView{}
	if id := q.Get("node"); id != "" {
		scope += ":node:" + id
	} else if id := q.Get("tunnel"); id != "" {
		scope += ":tunnel:" + id
	}
	if scope != "console" {
		raw, err := s.cfg.Store.QueryTraffic(r.Context(), scope, to.Add(-rg.span), to, rg.step)
		if err != nil {
			s.internal(w, err)
			return
		}
		for _, v := range raw {
			points = append(points, trafficPointView{T: v.T, BytesIn: v.BytesIn, BytesOut: v.BytesOut})
		}
	}
	counts, err := s.cfg.Store.QueryTraffic(r.Context(), scope+":ready", to.Add(-rg.span), to, rg.step)
	if err != nil {
		s.internal(w, err)
		return
	}
	var ready, total int64
	for _, p := range counts {
		ready += p.BytesIn
		total += p.BytesOut
	}
	writeJSON(w, 200, map[string]any{"ready": ready, "samples": total, "stepSec": int(rg.step.Seconds()), "points": points})
}
