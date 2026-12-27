package api

import (
	"errors"
	"net/http"

	"marmot/internal/config"
	"marmot/internal/link"
)

func (s *Server) handleCapabilities(w http.ResponseWriter, _ *http.Request, _ *authCtx) {
	writeJSON(w, http.StatusOK, map[string]any{"listeners": link.PairingCertificates(s.cfg.Node.Config())})
}

type previewRequest struct {
	Peer     *peerView        `json:"peer"`
	Create   *tunnelCreateReq `json:"create"`
	TunnelID string           `json:"tunnelId"`
	Update   *tunnelUpdateReq `json:"update"`
	Wizard   *link.TunnelSpec `json:"wizard"`
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request, _ *authCtx) {
	var req previewRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	expected := r.Header.Get("If-Match")
	if expected == "" {
		writeError(w, http.StatusPreconditionRequired, "precondition_required", "reload the tunnel list first")
		return
	}
	s.cfgMu.Lock()
	data, rev, err := s.readConfigFile()
	s.cfgMu.Unlock()
	if err != nil {
		s.internal(w, err)
		return
	}
	if expected != rev {
		writeError(w, http.StatusConflict, "version_conflict", "reload the tunnel list first")
		return
	}
	current, err := config.Parse(data)
	if err != nil {
		writeError(w, http.StatusConflict, "conflict", "repair the current configuration first")
		return
	}
	writeJSON(w, http.StatusOK, s.preview(current.Config, &req))
}

// validateCandidate uses the same TOML round trip as mutateConfigIfMatch.
// The object belongs to this request only and never reaches the reload path.
func validateCandidate(c *config.Config) (*config.Loaded, error) {
	b, err := config.Marshal(c)
	if err != nil {
		return nil, err
	}
	return config.Parse(b)
}

func (s *Server) preview(c *config.Config, p *previewRequest) validationResult {
	choices := 0
	for _, ok := range []bool{p.Create != nil, p.Update != nil, p.Wizard != nil} {
		if ok {
			choices++
		}
	}
	if choices > 1 || choices == 0 && p.Peer == nil || p.Wizard != nil && p.Peer != nil || (p.Update != nil) != (p.TunnelID != "") {
		return resultFrom(errors.New("select one tunnel operation"))
	}
	res := validationResult{Valid: true, Issues: []issueView{}}
	if p.Peer != nil {
		if err := editPeer(c, *p.Peer); err != nil {
			return resultFrom(err)
		}
		next, err := validateCandidate(c)
		if err != nil {
			return resultFrom(err)
		}
		c = next.Config
	}
	var err error
	switch {
	case p.Create != nil:
		err = createCandidate(c, *p.Create)
	case p.Update != nil:
		err = updateCandidate(c, p.TunnelID, *p.Update)
	case p.Wizard != nil:
		_, err = link.BuildTunnelAt(c, s.cfg.Node.PublicKey(), s.cfg.Node.Sign, *p.Wizard, s.now())
	}
	if err != nil {
		return resultFrom(err)
	}
	checked, err := validateCandidate(c)
	if err != nil {
		return resultFrom(err)
	}
	for _, is := range checked.Warnings {
		res.Issues = append(res.Issues, issueView{Severity: string(is.Severity), Path: is.Path, Message: is.Message})
	}
	return res
}
