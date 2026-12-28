package api

import (
	"net/http"

	"marmot/internal/config"
	"marmot/internal/node"
	"marmot/internal/transport"
)

func trialPort(c *config.Config, port int) bool {
	return port >= 1024 && port <= 65535 && collision(c, -1, port, port) == nil
}
func (s *Server) trialPermission(w http.ResponseWriter, r *http.Request, a *authCtx) {
	id := r.PathValue("peerId")
	if r.Method == "PUT" {
		var req struct {
			node.TrialRange
			Enabled bool `json:"enabled"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		if s.cfg.Node.AllowTrial(id, req.TrialRange, req.Enabled) != nil {
			writeError(w, 422, "permission", "check peer, port range and local storage")
			return
		}
		s.audit(r, a, "carrier.permission", id)
	}
	scope, on := s.cfg.Node.TrialPermission(id)
	view := map[string]any{"enabled": on, "low": scope.Low, "high": scope.High, "carriers": transport.Names()}
	if p := s.cfg.Node.TrialProgress(id); p != nil {
		view["progress"] = p
	}
	writeJSON(w, 200, view)
}
func (s *Server) trial(w http.ResponseWriter, r *http.Request, a *authCtx) {
	id := r.PathValue("peerId")
	if r.Method == "DELETE" {
		s.cfg.Node.CancelTrial(id)
		s.audit(r, a, "carrier.cancel", id)
		w.WriteHeader(204)
		return
	}
	var input node.TrialRequest
	if !decodeJSON(w, r, &input) {
		return
	}
	s.audit(r, a, "carrier.trial", id)
	rows, code := s.cfg.Node.RunTrials(r.Context(), id, input)
	if code != "" {
		writeError(w, 422, code, "trial "+code)
		return
	}
	writeJSON(w, 200, node.TrialProgress{Rows: rows, Stage: "done", Total: len(rows), Tied: node.TrialTie(rows)})
}
