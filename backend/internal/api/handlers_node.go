package api

import (
	"fmt"
	"net/http"
	"runtime"
	"time"

	"marmot/internal/config"
	"marmot/internal/node"
	"marmot/internal/store"
	"marmot/internal/telemetry"
)

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	// Bootstrap starts listeners before the dialing nodes exist. The
	// default process probe must not wait on a circular dependency.
	ready := s.cfg.Node.Running
	switch r.URL.Query().Get("scope") {
	case "", "process":
	case "traffic":
		ready = s.cfg.Node.ReadyForTraffic
	default:
		http.Error(w, "invalid readiness scope", http.StatusBadRequest)
		return
	}
	if !ready() {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("node not ready\n"))
		return
	}
	_, _ = w.Write([]byte("ready\n"))
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request, a *authCtx) {
	writeJSON(w, http.StatusOK, statusView(s.cfg.Node.Snapshot(), s.now()))
}

func statusView(st node.Status, now time.Time) nodeStatusView {
	hm := sampleHostMetrics()
	v := nodeStatusView{
		NodeID:         st.NodeID,
		Role:           st.Role,
		Version:        st.Version,
		Parallelism:    runtime.GOMAXPROCS(0),
		MemoryLimit:    telemetry.MemoryLimit(),
		MemoryPressure: telemetry.MemoryPressure(),
		DialCapacity:   node.DialCapacity(),
		CPUPct:         hm.CPUPct,
		MemPct:         hm.MemPct,
		KernelBBR:      hm.KernelBBR,
		Peers:          []peerHealthView{},
	}
	if st.Running {
		v.UptimeSec = int64(now.Sub(st.Started).Seconds())
	}
	var lossSum float64
	var lossCount int
	for _, p := range st.Peers {
		v.BytesIn += p.BytesRecv
		v.BytesOut += p.BytesSent
		for i := range p.Sessions {
			ss := &p.Sessions[i]
			v.Sessions++
			v.Streams += ss.Streams
			for k := range ss.Paths {
				pi := &ss.Paths[k]
				v.FECRecovered += pi.Recovered
				rtt := float64(pi.RTT.Microseconds()) / 1000
				if rtt > 0 && (v.BestRTTMs == 0 || rtt < v.BestRTTMs) {
					v.BestRTTMs = rtt
					v.BestJitterMs = float64(pi.RTTVar.Microseconds()) / 1000
				}
				lossSum += lossOf(pi) * 100
				lossCount++
			}
		}
		v.Peers = append(v.Peers, healthOf(p))
	}
	if lossCount > 0 {
		v.LossPct = lossSum / float64(lossCount)
	}
	return v
}

// healthOf summarises a peer: its state, its active paths, and the RTT
// and loss of the active path of its first ready session.
func healthOf(p node.PeerStatus) peerHealthView {
	h := peerHealthView{
		ID:            string(p.ID),
		State:         p.State,
		BytesSent:     p.BytesSent,
		BytesRecv:     p.BytesRecv,
		QuotaBytes:    p.QuotaBytes,
		RateBps:       p.RateBps,
		QuotaExceeded: p.QuotaExceeded,
	}
	for j := range p.Sessions {
		ss := &p.Sessions[j]
		for i := range ss.Paths {
			pi := &ss.Paths[i]
			if !pi.Active {
				continue
			}
			h.ActivePaths++
			if h.RTTMs == 0 && ss.Ready {
				h.RTTMs = float64(pi.RTT.Microseconds()) / 1000
				h.LossPct = lossOf(pi) * 100
			}
		}
	}
	return h
}

// lossOf is the controller's loss for the path, or the session's own
// count before the controller has rated it.
func lossOf(pi *sessionPath) float64 {
	if pi.Scored {
		return pi.Loss
	}
	return pi.PathInfo.Loss
}

func (s *Server) handleIdentity(w http.ResponseWriter, r *http.Request, a *authCtx) {
	c := s.cfg.Node.Config()
	// The signed token includes shared listener secrets. Only the identity is public.
	if a.admin.Role == store.RoleViewer {
		writeJSON(w, http.StatusOK, identityView{NodeID: c.Node.ID, PublicKey: config.FormatPublicKey(s.cfg.Node.PublicKey())})
		return
	}
	tok, err := makeJoinToken(c, s.cfg.Node.PublicKey(), s.cfg.Node.Sign, s.now())
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, identityView{NodeID: c.Node.ID,
		PublicKey: config.FormatPublicKey(s.cfg.Node.PublicKey()), JoinToken: tok})
}

func (s *Server) handlePeerPaths(w http.ResponseWriter, r *http.Request, a *authCtx) {
	id := r.PathValue("peerId")
	st := s.cfg.Node.Snapshot()
	for _, p := range st.Peers {
		if string(p.ID) != id {
			continue
		}
		out := []pathView{}
		for j := range p.Sessions {
			ss := &p.Sessions[j]
			for i := range ss.Paths {
				out = append(out, pathViewOf(ss.ID, &ss.Paths[i], s.now()))
			}
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	writeError(w, http.StatusNotFound, "not_found", "no such peer")
}

// pathViewOf reports one path. Score maps the controller's score (lower
// is better, about milliseconds) to 0..1, higher better (ADR-0015); a v1
// path or one not rated yet gets an RTT-based estimate. Throughput is the
// average since the path came up.
func pathViewOf(sessionID string, pi *sessionPath, now time.Time) pathView {
	rttMs := float64(pi.RTT.Microseconds()) / 1000
	v := pathView{
		ID: fmt.Sprintf("%s/%d", sessionID, pi.ID), Local: pi.Meta.Local, Remote: pi.Meta.Remote,
		Transport: pi.Meta.Transport, Role: "standby", RTTMs: rttMs,
		JitterMs: float64(pi.RTTVar.Microseconds()) / 1000, LossPct: lossOf(pi) * 100,
	}
	if age := now.Sub(pi.Registered).Seconds(); age > 0 {
		v.ThroughputBps = int64(float64(pi.BytesSent+pi.BytesRecv) * 8 / age)
	}
	if pi.Active {
		v.Role = "active"
	}
	switch {
	case pi.Scored:
		v.Score = 1 / (1 + pi.Score/100)
	case pi.Active:
		v.Score = 1
	case rttMs > 0:
		v.Score = 1 / (1 + rttMs/100)
	}
	return v
}
