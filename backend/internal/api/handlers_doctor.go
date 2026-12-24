package api

import (
	"net/http"
	"time"

	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/doctor"
)

type doctorRequest struct {
	Peer      string `json:"peer"`
	Transport string `json:"transport"`
}

type doctorReportView struct {
	Skipped []string        `json:"skipped_transports,omitempty"`
	Results []doctor.Result `json:"results"`
}

func (s *Server) handleDoctor(w http.ResponseWriter, r *http.Request, a *authCtx) {
	var req doctorRequest
	if r.ContentLength != 0 {
		if !decodeJSON(w, r, &req) {
			return
		}
	}
	cfg := s.cfg.Node.Config()
	id, err := crypto.LoadIdentity(cfg.Node.IdentityKeyFile)
	if err != nil {
		s.internal(w, err)
		return
	}
	targets, skipped, err := doctor.TargetsFromConfig(cfg, req.Peer, req.Transport)
	if err != nil {
		s.internal(w, err)
		return
	}
	results := doctor.Probe(r.Context(), doctor.Config{
		Local:         id,
		LocalID:       core.NodeID(cfg.Node.ID),
		DialTimeout:   4 * time.Second,
		ProbeDuration: 600 * time.Millisecond,
	}, targets)
	if results == nil {
		results = []doctor.Result{}
	}
	writeJSON(w, http.StatusOK, doctorReportView{Skipped: skipped, Results: results})
}

type speedTestRequest struct {
	Peer    string `json:"peer"`
	Seconds int    `json:"seconds"` // of each direction
	Streams int    `json:"streams"`
}

// handleSpeedTest runs one test at a time: two would measure each other.
func (s *Server) handleSpeedTest(w http.ResponseWriter, r *http.Request, a *authCtx) {
	var req speedTestRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	peer, err := core.ParseNodeID(req.Peer)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "peer: "+err.Error())
		return
	}
	if req.Seconds == 0 {
		req.Seconds = 5
	}
	if req.Streams == 0 {
		req.Streams = 4
	}
	if req.Seconds < 1 || req.Seconds > 15 || req.Streams < 1 || req.Streams > 16 {
		writeError(w, http.StatusBadRequest, "bad_request", "seconds must be 1..15 and streams 1..16")
		return
	}
	if !s.speedTest.TryLock() {
		writeError(w, http.StatusConflict, "busy", "a speed test is already running")
		return
	}
	defer s.speedTest.Unlock()
	s.audit(r, a, "node.speedtest", req.Peer)
	res, err := s.cfg.Node.SpeedTest(r.Context(), peer, time.Duration(req.Seconds)*time.Second, req.Streams)
	if err != nil {
		writeError(w, http.StatusBadGateway, "speedtest_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}
