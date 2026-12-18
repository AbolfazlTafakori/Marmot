package api

import (
	"net/http"
	"strings"

	"marmot/internal/config"
	"marmot/internal/node"
)

type membershipRequest struct {
	Enabled   *bool    `json:"enabled"`
	TunnelIDs []string `json:"tunnelIds"`
}

func (s *Server) handlePeerMemberships(w http.ResponseWriter, r *http.Request, a *authCtx) {
	id := r.PathValue("peerId")
	version := r.Header.Get("If-Match")
	if version == "" {
		writeError(w, http.StatusPreconditionRequired, "revision_required", "send the tunnel list revision")
		return
	}
	var req membershipRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	_, warnings, err := s.mutateConfigIfMatch(version, func(c *config.Config) error {
		return applyMemberships(c, id, req, s.cfg.Node.Tunnels())
	})
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	action := "peer.memberships.disable"
	if *req.Enabled {
		action = "peer.memberships.enable"
	}
	s.audit(r, a, action, id+" "+strings.Join(req.TunnelIDs, ","))
	writeJSON(w, http.StatusOK, map[string]any{"warnings": append([]string{}, warnings...)})
}

// Validate the entire selection against one live snapshot before touching
// config. Only change the flag, preserving quotas, source addresses and roles.
func applyMemberships(c *config.Config, id string, req membershipRequest, live []node.TunnelStatus) error {
	if req.Enabled == nil || len(req.TunnelIDs) == 0 || len(req.TunnelIDs) > 256 {
		return &apiError{422, "invalid_selection", "select 1 to 256 tunnels and an explicit enabled state"}
	}
	selected := make(map[string]bool, len(req.TunnelIDs))
	for _, tid := range req.TunnelIDs {
		if tid == "" || selected[tid] {
			return &apiError{422, "invalid_selection", "missing or duplicate tunnel ID"}
		}
		selected[tid] = true
	}
	ready := make(map[string]map[string]node.TunnelMemberStatus)
	for i := range live {
		t := &live[i]
		if !selected[t.ID] || !t.Enabled || t.QuotaExceeded {
			continue
		}
		ready[t.ID] = map[string]node.TunnelMemberStatus{}
		for _, m := range t.Members {
			if m.Enabled && m.Ready && m.Lanes >= max(1, t.Policy.MinReadyLanes) && m.PeerID != id {
				ready[t.ID][m.PeerID] = m
			}
		}
	}
	var targets []*config.TunnelMember
	for i := range c.Tunnels {
		t := &c.Tunnels[i]
		if !selected[t.ID] {
			continue
		}
		for j := range t.Members {
			m := &t.Members[j]
			if m.PeerID != id {
				continue
			}
			if !*req.Enabled && m.IsEnabled() && t.IsEnabled() {
				safe := false
				for _, alt := range t.Members {
					if candidate, ok := ready[t.ID][alt.PeerID]; ok && alt.IsEnabled() && candidate.Role == m.Role && (alt.Quota == 0 || candidate.BytesUsed < uint64(alt.Quota)) && alt.Role == m.Role {
						safe = true
						break
					}
				}
				if !safe {
					return &apiError{409, "no_ready_alternative", "no ready replacement with the same role in " + t.ID}
				}
			}
			targets = append(targets, m)
			break
		}
	}
	if len(targets) != len(selected) {
		return &apiError{404, "not_found", "peer membership not found"}
	}
	for _, m := range targets {
		enabled := *req.Enabled
		m.Enabled = &enabled
	}
	return nil
}
