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
