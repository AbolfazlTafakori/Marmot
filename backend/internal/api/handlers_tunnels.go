package api

import (
	"errors"
	"net/http"
	"time"

	"marmot/internal/config"
	"marmot/internal/link"
)

type tunnelWizardResponse struct {
	PeerID   string   `json:"peerId"`
	URI      string   `json:"uri"`
	Command  string   `json:"command"`
	Warnings []string `json:"warnings,omitempty"`
}

type tunnelJoinRequest struct {
	URI string `json:"uri"`
}

func (s *Server) handleTunnelWizard(w http.ResponseWriter, r *http.Request, a *authCtx) {
	var spec link.TunnelSpec
	if !decodeJSON(w, r, &spec) {
		return
	}
	now := s.now()
	var uri string
	_, warnings, err := s.mutateConfigIfMatch(r.Header.Get("If-Match"), func(c *config.Config) error {
		u, err := link.BuildTunnelAt(c, s.cfg.Node.PublicKey(), s.cfg.Node.Sign, spec, now)
		if err != nil {
			return &apiError{http.StatusBadRequest, "bad_request", err.Error()}
		}
		uri = u
		return nil
	})
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	s.audit(r, a, "tunnel.wizard", spec.Name)
	writeJSON(w, http.StatusCreated, tunnelWizardResponse{
		PeerID:   spec.Name,
		URI:      uri,
		Command:  "sudo marmot link apply '" + uri + "'",
		Warnings: warnings,
	})
}

func (s *Server) isLinkReplay(key string, now time.Time) bool {
	s.usedLinksMu.Lock()
	defer s.usedLinksMu.Unlock()
	for k, exp := range s.usedLinks {
		if !exp.After(now) {
			delete(s.usedLinks, k)
		}
	}
	_, used := s.usedLinks[key]
	return used
}

func (s *Server) markLinkUsed(key string, exp time.Time) bool {
	s.usedLinksMu.Lock()
	defer s.usedLinksMu.Unlock()
	if _, used := s.usedLinks[key]; used {
		return false
	}
	s.usedLinks[key] = exp
	return true
}

func (s *Server) handleTunnelJoin(w http.ResponseWriter, r *http.Request, a *authCtx) {
	var req tunnelJoinRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	now := s.now()
	env, err := link.ParseURIAt(req.URI, now)
	if err != nil {
		if errors.Is(err, link.ErrInvalidLink) {
			writeError(w, http.StatusBadRequest, "bad_token", err.Error())
			return
		}
		s.internal(w, err)
		return
	}

	replayKey := link.ReplayKey(env)
	if s.isLinkReplay(replayKey, now) {
		writeError(w, http.StatusBadRequest, "bad_token", "pairing link has already been used")
		return
	}
	exp := time.Unix(env.IssuedAt, 0).Add(link.LinkTTL + 2*time.Minute)
	if !s.markLinkUsed(replayKey, exp) {
		writeError(w, http.StatusBadRequest, "bad_token", "pairing link has already been used")
		return
	}

	loaded, warnings, err := s.mutateConfig(func(c *config.Config) error {
		if err := link.ApplyEnvelope(c, env); err != nil {
			return &apiError{http.StatusBadRequest, "bad_request", err.Error()}
		}
		return nil
	})
	if err != nil {
		// Release the replay reservation if the config mutation itself failed.
		s.usedLinksMu.Lock()
		delete(s.usedLinks, replayKey)
		s.usedLinksMu.Unlock()
		s.writeConfigError(w, err)
		return
	}

	replyURI, err := link.ExportReplyLinkAt(loaded.Config, s.cfg.Node.PublicKey(), s.cfg.Node.Sign, env, now)
	if err != nil {
		s.internal(w, err)
		return
	}

	s.audit(r, a, "tunnel.join", env.InitiatorID)
	writeJSON(w, http.StatusOK, tunnelWizardResponse{
		PeerID:   env.InitiatorID,
		URI:      replyURI,
		Command:  "sudo marmot link apply '" + replyURI + "'",
		Warnings: warnings,
	})
}

func (s *Server) handleTunnelLink(w http.ResponseWriter, r *http.Request, a *authCtx) {
	peerID := r.PathValue("peerId")
	cfg := s.cfg.Node.Config()
	found := false
	for i := range cfg.Peers {
		if cfg.Peers[i].ID == peerID {
			found = true
			break
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "no such tunnel/peer")
		return
	}
	uri, err := link.ExportPeerLinkAt(cfg, s.cfg.Node.PublicKey(), s.cfg.Node.Sign, peerID, s.now())
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tunnelWizardResponse{
		PeerID:  peerID,
		URI:     uri,
		Command: "sudo marmot link apply '" + uri + "'",
	})
}
