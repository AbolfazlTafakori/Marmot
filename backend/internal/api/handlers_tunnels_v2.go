package api

import (
	"errors"
	"net/http"
	"time"

	"marmot/internal/config"
	"marmot/internal/node"
)

type tunnelMemberView struct {
	PeerID    string `json:"peerId"`
	Role      string `json:"role"`
	Weight    int    `json:"weight"`
	Priority  int    `json:"priority"`
	Enabled   bool   `json:"enabled"`
	Ready     bool   `json:"ready"`
	Lanes     int    `json:"lanes"`
	BytesUsed uint64 `json:"bytesUsed"`
}

type tunnelServiceView struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Bind       string   `json:"bind,omitempty"`
	Port       uint16   `json:"port"`
	TargetPort uint16   `json:"targetPort,omitempty"`
	Protocols  []string `json:"protocols"`
	Class      string   `json:"class"`
	QuotaBytes uint64   `json:"quotaBytes,omitempty"`
	RateBps    uint64   `json:"rateBps,omitempty"`
}

type tunnelView struct {
	ID            string              `json:"id"`
	Name          string              `json:"name"`
	Enabled       bool                `json:"enabled"`
	State         string              `json:"state"`
	Mode          string              `json:"mode"`
	Profile       string              `json:"profile"`
	Routing       string              `json:"routing"`
	Generation    uint64              `json:"generation"`
	ReadyMembers  int                 `json:"readyMembers"`
	TotalMembers  int                 `json:"totalMembers"`
	ActiveLanes   int                 `json:"activeLanes"`
	StandbyLanes  int                 `json:"standbyLanes"`
	BytesUsed     uint64              `json:"bytesUsed"`
	QuotaBytes    uint64              `json:"quotaBytes"`
	QuotaExceeded bool                `json:"quotaExceeded"`
	LastError     string              `json:"lastError,omitempty"`
	UpdatedAt     string              `json:"updatedAt"`
	Members       []tunnelMemberView  `json:"members"`
	Services      []tunnelServiceView `json:"services"`
}

type tunnelCreateReq struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Mode              string `json:"mode"`
	Profile           string `json:"profile"`
	Routing           string `json:"routing"`
	TargetActiveLanes int    `json:"targetActiveLanes"`
	WarmStandbyLanes  int    `json:"warmStandbyLanes"`
	QuotaBytes        int64  `json:"quotaBytes"`
	RateBps           int64  `json:"rateBps"`
	Members           []struct {
		PeerID   string `json:"peerId"`
		Role     string `json:"role"`
		Weight   int    `json:"weight"`
		Priority int    `json:"priority"`
	} `json:"members"`
	Services []struct {
		ID         string   `json:"id"`
		Kind       string   `json:"kind"`
		Bind       string   `json:"bind"`
		Port       uint16   `json:"port"`
		TargetPort uint16   `json:"targetPort"`
		Protocols  []string `json:"protocols"`
		Class      string   `json:"class"`
	} `json:"services"`
}

type tunnelCloneReq struct {
	NewID   string `json:"newId"`
	NewName string `json:"newName"`
	NewPort uint16 `json:"newPort"`
}

func toTunnelView(t *node.TunnelStatus) tunnelView {
	members := make([]tunnelMemberView, 0, len(t.Members))
	for _, m := range t.Members {
		members = append(members, tunnelMemberView{
			PeerID:    m.PeerID,
			Role:      m.Role,
			Weight:    m.Weight,
			Priority:  m.Priority,
			Enabled:   m.Enabled,
			Ready:     m.Ready,
			Lanes:     m.Lanes,
			BytesUsed: m.BytesUsed,
		})
	}
	services := make([]tunnelServiceView, 0, len(t.Services))
	for i := range t.Services {
		sv := &t.Services[i]
		services = append(services, tunnelServiceView{
			ID:         sv.ID,
			Kind:       sv.Kind,
			Bind:       sv.Bind,
			Port:       sv.Port,
			TargetPort: sv.TargetPort,
			Protocols:  sv.Protocols,
			Class:      sv.Class,
			QuotaBytes: uint64(max(sv.Quota, 0)),
			RateBps:    uint64(max(sv.RateBps, 0)),
		})
	}
	return tunnelView{
		ID:            t.ID,
		Name:          t.Name,
		Enabled:       t.Enabled,
		State:         string(t.State),
		Mode:          t.Mode,
		Profile:       t.Profile,
		Routing:       t.Routing,
		Generation:    t.Generation,
		ReadyMembers:  t.ReadyMembers,
		TotalMembers:  t.TotalMembers,
		ActiveLanes:   t.ActiveLanes,
		StandbyLanes:  t.StandbyLanes,
		BytesUsed:     t.BytesUsed,
		QuotaBytes:    t.QuotaBytes,
		QuotaExceeded: t.QuotaExceeded,
		LastError:     t.LastError,
		UpdatedAt:     t.UpdatedAt.UTC().Format(time.RFC3339),
		Members:       members,
		Services:      services,
	}
}

func (s *Server) handleTunnelsList(w http.ResponseWriter, _ *http.Request, _ *authCtx) {
	list := s.cfg.Node.Tunnels()
	views := make([]tunnelView, 0, len(list))
	for i := range list {
		views = append(views, toTunnelView(&list[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tunnels": views})
}

func (s *Server) handleTunnelCreate(w http.ResponseWriter, r *http.Request, a *authCtx) {
	var req tunnelCreateReq
	if !decodeJSON(w, r, &req) {
		return
	}
	enabled := true
	tun := config.Tunnel{
		ID:      req.ID,
		Name:    req.Name,
		Enabled: &enabled,
		Mode:    req.Mode,
		Profile: req.Profile,
		Policy: config.TunnelPolicy{
			Routing:           req.Routing,
			TargetActiveLanes: req.TargetActiveLanes,
			WarmStandbyLanes:  req.WarmStandbyLanes,
			Quota:             config.ByteSize(req.QuotaBytes),
			RateBps:           config.ByteSize(req.RateBps),
		},
	}
	for _, m := range req.Members {
		tun.Members = append(tun.Members, config.TunnelMember{
			PeerID:   m.PeerID,
			Role:     m.Role,
			Weight:   m.Weight,
			Priority: m.Priority,
		})
	}
	for _, sv := range req.Services {
		tun.Services = append(tun.Services, config.TunnelService{
			ID:         sv.ID,
			Kind:       sv.Kind,
			Bind:       sv.Bind,
			Port:       sv.Port,
			TargetPort: sv.TargetPort,
			Protocols:  sv.Protocols,
			Class:      sv.Class,
		})
	}

	loaded, warnings, err := s.mutateConfig(func(c *config.Config) error {
		c.SchemaVersion = 2
		c.Tunnels = append(c.Tunnels, tun)
		return nil
	})
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	s.audit(r, a, "tunnel.create", req.ID)
	var created tunnelView
	list := s.cfg.Node.Tunnels()
	for i := range list {
		if list[i].ID == req.ID {
			created = toTunnelView(&list[i])
			break
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"version":  loaded.Version,
		"tunnel":   created,
		"warnings": warnings,
	})
}

func (s *Server) handleTunnelStart(w http.ResponseWriter, r *http.Request, a *authCtx) {
	id := r.PathValue("tunnelId")
	if err := s.cfg.Node.StartTunnel(id); err != nil {
		if errors.Is(err, node.ErrTunnelNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "tunnel not found")
			return
		}
		s.internal(w, err)
		return
	}
	s.audit(r, a, "tunnel.start", id)
	list := s.cfg.Node.Tunnels()
	for i := range list {
		if list[i].ID == id {
			writeJSON(w, http.StatusOK, toTunnelView(&list[i]))
			return
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "tunnel not found")
}

func (s *Server) handleTunnelStop(w http.ResponseWriter, r *http.Request, a *authCtx) {
	id := r.PathValue("tunnelId")
	if err := s.cfg.Node.StopTunnel(id); err != nil {
		if errors.Is(err, node.ErrTunnelNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "tunnel not found")
			return
		}
		s.internal(w, err)
		return
	}
	s.audit(r, a, "tunnel.stop", id)
	list := s.cfg.Node.Tunnels()
	for i := range list {
		if list[i].ID == id {
			writeJSON(w, http.StatusOK, toTunnelView(&list[i]))
			return
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "tunnel not found")
}

func (s *Server) handleTunnelDelete(w http.ResponseWriter, r *http.Request, a *authCtx) {
	id := r.PathValue("tunnelId")
	loaded, warnings, err := s.mutateConfig(func(c *config.Config) error {
		found := false
		next := make([]config.Tunnel, 0, len(c.Tunnels))
		for i := range c.Tunnels {
			if c.Tunnels[i].ID == id {
				found = true
				continue
			}
			next = append(next, c.Tunnels[i])
		}
		if !found {
			return &apiError{http.StatusNotFound, "not_found", "tunnel not found"}
		}
		c.Tunnels = next
		return nil
	})
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	s.audit(r, a, "tunnel.delete", id)
	writeJSON(w, http.StatusOK, map[string]any{"version": loaded.Version, "warnings": warnings})
}

func (s *Server) handleTunnelUpdate(w http.ResponseWriter, r *http.Request, a *authCtx) {
	id := r.PathValue("tunnelId")
	var req tunnelCreateReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if ifMatch := r.Header.Get("If-Match"); ifMatch != "" {
		if _, version, err := s.readConfigFile(); err == nil && version != "" && version != ifMatch {
			writeError(w, http.StatusConflict, "version_conflict", "configuration was modified concurrently; reload and retry")
			return
		}
	}
	loaded, warnings, err := s.mutateConfig(func(c *config.Config) error {
		idx := -1
		for i := range c.Tunnels {
			if c.Tunnels[i].ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return &apiError{http.StatusNotFound, "not_found", "tunnel not found"}
		}
		cur := c.Tunnels[idx]
		if req.Name != "" {
			cur.Name = req.Name
		}
		if req.Mode != "" {
			cur.Mode = req.Mode
		}
		if req.Profile != "" {
			cur.Profile = req.Profile
		}
		if req.Routing != "" {
			cur.Policy.Routing = req.Routing
		}
		if req.TargetActiveLanes > 0 {
			cur.Policy.TargetActiveLanes = req.TargetActiveLanes
		}
		if req.WarmStandbyLanes >= 0 && req.WarmStandbyLanes != cur.Policy.WarmStandbyLanes {
			cur.Policy.WarmStandbyLanes = req.WarmStandbyLanes
		}
		if req.QuotaBytes >= 0 {
			cur.Policy.Quota = config.ByteSize(req.QuotaBytes)
		}
		if req.RateBps >= 0 {
			cur.Policy.RateBps = config.ByteSize(req.RateBps)
		}
		if len(req.Members) > 0 {
			cur.Members = cur.Members[:0]
			for _, m := range req.Members {
				cur.Members = append(cur.Members, config.TunnelMember{
					PeerID:   m.PeerID,
					Role:     m.Role,
					Weight:   m.Weight,
					Priority: m.Priority,
				})
			}
		}
		if len(req.Services) > 0 {
			cur.Services = cur.Services[:0]
			for _, sv := range req.Services {
				cur.Services = append(cur.Services, config.TunnelService{
					ID:         sv.ID,
					Kind:       sv.Kind,
					Bind:       sv.Bind,
					Port:       sv.Port,
					TargetPort: sv.TargetPort,
					Protocols:  sv.Protocols,
					Class:      sv.Class,
				})
			}
		}
		c.Tunnels[idx] = cur
		return nil
	})
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	s.audit(r, a, "tunnel.update", id)
	var updated tunnelView
	list := s.cfg.Node.Tunnels()
	for i := range list {
		if list[i].ID == id {
			updated = toTunnelView(&list[i])
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":  loaded.Version,
		"tunnel":   updated,
		"warnings": warnings,
	})
}

func (s *Server) handleTunnelClone(w http.ResponseWriter, r *http.Request, a *authCtx) {
	srcID := r.PathValue("tunnelId")
	var req tunnelCloneReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.NewID == "" {
		req.NewID = srcID + "-copy"
	}
	loaded, warnings, err := s.mutateConfig(func(c *config.Config) error {
		var src *config.Tunnel
		for i := range c.Tunnels {
			if c.Tunnels[i].ID == srcID {
				cp := c.Tunnels[i]
				src = &cp
				break
			}
		}
		if src == nil {
			return &apiError{http.StatusNotFound, "not_found", "tunnel not found"}
		}
		cloned := *src
		cloned.ID = req.NewID
		if req.NewName != "" {
			cloned.Name = req.NewName
		} else {
			cloned.Name = src.Name + " (Copy)"
		}
		cloned.Members = append([]config.TunnelMember(nil), src.Members...)
		cloned.Services = make([]config.TunnelService, len(src.Services))
		copy(cloned.Services, src.Services)
		if req.NewPort > 0 && len(cloned.Services) > 0 {
			cloned.Services[0].Port = req.NewPort
		}
		c.SchemaVersion = 2
		c.Tunnels = append(c.Tunnels, cloned)
		return nil
	})
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	s.audit(r, a, "tunnel.clone", srcID+"->"+req.NewID)
	var created tunnelView
	list := s.cfg.Node.Tunnels()
	for i := range list {
		if list[i].ID == req.NewID {
			created = toTunnelView(&list[i])
			break
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"version":  loaded.Version,
		"tunnel":   created,
		"warnings": warnings,
	})
}
