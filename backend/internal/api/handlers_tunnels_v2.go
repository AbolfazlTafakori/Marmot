package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"marmot/internal/config"
	"marmot/internal/node"
)

type laneView struct {
	Profile      string  `json:"profile,omitempty"`
	Sent         string  `json:"sentBytesText"`
	Received     string  `json:"receivedBytesText"`
	LaneDecision string  `json:"laneDecision,omitempty"`
	Session      string  `json:"session"`
	ID           uint64  `json:"id"`
	IDText       string  `json:"idText"`
	Transport    string  `json:"transport"`
	State        string  `json:"state"`
	RTTMs        float64 `json:"rttMs,omitempty"`
	Acked        *uint64 `json:"ackedBytes,omitempty"`
}
type tunnelMemberView struct {
	LanePolicy *config.LaneOverride `json:"lanePolicy,omitempty"`
	SourceIPs  []string             `json:"sourceIPs,omitempty"`
	Paths      []laneView           `json:"paths,omitempty"`
	PeerID     string               `json:"peerId"`
	Role       string               `json:"role"`
	Weight     int                  `json:"weight"`
	Priority   int                  `json:"priority"`
	Enabled    bool                 `json:"enabled"`
	Ready      bool                 `json:"ready"`
	Lanes      int                  `json:"lanes"`
	BytesUsed  uint64               `json:"bytesUsed"`
}

type tunnelServiceView struct {
	Direction  string   `json:"direction,omitempty"`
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
	RateBps             int64               `json:"rateBps"`
	MinReadyLanes       int                 `json:"minReadyLanes"`
	AdaptiveLanes       bool                `json:"adaptiveLanes"`
	TargetActiveLanes   int                 `json:"targetActiveLanes"`
	WarmStandbyLanes    int                 `json:"warmStandbyLanes"`
	MaxTotalLanes       int                 `json:"maxTotalLanes"`
	FailoverAfterSec    int                 `json:"failoverAfterSeconds"`
	FailbackAfterSec    int                 `json:"failbackAfterSeconds"`
	FailoverLoss        int                 `json:"failoverLossPercent"`
	AllowAmbiguousRetry bool                `json:"allowAmbiguousRetry"`
	ID                  string              `json:"id"`
	Name                string              `json:"name"`
	Enabled             bool                `json:"enabled"`
	State               string              `json:"state"`
	Mode                string              `json:"mode"`
	Profile             string              `json:"profile"`
	Routing             string              `json:"routing"`
	Generation          uint64              `json:"generation"`
	ReadyMembers        int                 `json:"readyMembers"`
	TotalMembers        int                 `json:"totalMembers"`
	ActiveLanes         int                 `json:"activeLanes"`
	StandbyLanes        int                 `json:"standbyLanes"`
	BytesUsed           uint64              `json:"bytesUsed"`
	QuotaBytes          uint64              `json:"quotaBytes"`
	QuotaReset          string              `json:"quotaReset"`
	QuotaExceeded       bool                `json:"quotaExceeded"`
	LastError           string              `json:"lastError,omitempty"`
	UpdatedAt           string              `json:"updatedAt"`
	Members             []tunnelMemberView  `json:"members"`
	Services            []tunnelServiceView `json:"services"`
}

type tunnelMemberReq struct {
	LanePolicy   *config.LaneOverride `json:"lanePolicy,omitempty"`
	InheritLanes bool                 `json:"inheritLanes,omitempty"`
	SourceIPs    []string             `json:"sourceIPs,omitempty"`
	PeerID       string               `json:"peerId"`
	Role         string               `json:"role"`
	Weight       int                  `json:"weight"`
	Priority     int                  `json:"priority"`
}

type tunnelServiceReq struct {
	Direction  string   `json:"direction,omitempty"`
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Bind       string   `json:"bind"`
	Port       uint16   `json:"port"`
	TargetPort uint16   `json:"targetPort"`
	Protocols  []string `json:"protocols"`
	Class      string   `json:"class"`
}

type tunnelCreateReq struct {
	ID                  string             `json:"id"`
	Name                string             `json:"name"`
	Mode                string             `json:"mode"`
	Profile             string             `json:"profile"`
	Routing             string             `json:"routing"`
	MinReadyLanes       int                `json:"minReadyLanes"`
	AdaptiveLanes       bool               `json:"adaptiveLanes"`
	TargetActiveLanes   int                `json:"targetActiveLanes"`
	WarmStandbyLanes    int                `json:"warmStandbyLanes"`
	MaxTotalLanes       int                `json:"maxTotalLanes"`
	FailoverAfterSec    int                `json:"failoverAfterSeconds"`
	FailbackAfterSec    int                `json:"failbackAfterSeconds"`
	FailoverLoss        int                `json:"failoverLossPercent"`
	AllowAmbiguousRetry bool               `json:"allowAmbiguousRetry"`
	QuotaBytes          int64              `json:"quotaBytes"`
	QuotaReset          string             `json:"quotaReset"`
	RateBps             int64              `json:"rateBps"`
	Members             []tunnelMemberReq  `json:"members"`
	Services            []tunnelServiceReq `json:"services"`
}

// tunnelUpdateReq uses pointer fields so omitted fields (nil) are strictly
// distinguished from explicit zero/false/empty values on partial updates (R01).
type tunnelUpdateReq struct {
	Enabled             *bool               `json:"enabled"`
	Name                *string             `json:"name"`
	Mode                *string             `json:"mode"`
	Profile             *string             `json:"profile"`
	Routing             *string             `json:"routing"`
	MinReadyLanes       *int                `json:"minReadyLanes"`
	AdaptiveLanes       *bool               `json:"adaptiveLanes"`
	TargetActiveLanes   *int                `json:"targetActiveLanes"`
	WarmStandbyLanes    *int                `json:"warmStandbyLanes"`
	MaxTotalLanes       *int                `json:"maxTotalLanes"`
	FailoverAfterSec    *int                `json:"failoverAfterSeconds"`
	FailbackAfterSec    *int                `json:"failbackAfterSeconds"`
	FailoverLoss        *int                `json:"failoverLossPercent"`
	AllowAmbiguousRetry *bool               `json:"allowAmbiguousRetry"`
	QuotaBytes          *int64              `json:"quotaBytes"`
	QuotaReset          *string             `json:"quotaReset"`
	RateBps             *int64              `json:"rateBps"`
	Members             *[]tunnelMemberReq  `json:"members"`
	Services            *[]tunnelServiceReq `json:"services"`
}

type tunnelCloneReq struct {
	NewID    string   `json:"newId"`
	NewName  string   `json:"newName"`
	NewPort  uint16   `json:"newPort"`
	NewPorts []uint16 `json:"newPorts"`
}

func (s *Server) toTunnelView(t *node.TunnelStatus) tunnelView {
	overrides := map[string]*config.LaneOverride{}
	tunRows := s.cfg.Node.Config().Tunnels
	for tunIndex := range tunRows {
		tun := &tunRows[tunIndex]
		if tun.ID == t.ID {
			for _, member := range tun.Members {
				overrides[member.PeerID] = member.Lanes
			}
			break
		}
	}
	members := make([]tunnelMemberView, 0, len(t.Members))
	for _, m := range t.Members {
		paths := make([]laneView, 0, len(m.Paths))
		for i := range m.Paths {
			path := &m.Paths[i]
			p := path.Path
			v := laneView{Profile: p.Meta.Profile, Sent: strconv.FormatUint(p.BytesSent, 10), Received: strconv.FormatUint(p.BytesRecv, 10),
				LaneDecision: path.LaneDecision, Session: path.Session, ID: p.ID, IDText: strconv.FormatUint(p.ID, 10), Transport: p.Meta.Transport, State: "standby", RTTMs: float64(p.RTT.Microseconds()) / 1000}
			switch {
			case p.Draining:
				v.State = "draining"
			case p.Suspect:
				v.State = "suspect"
			case p.Active:
				v.State = "active"
			}
			if path.Version == 2 {
				v.Acked = &p.UsefulBytesAcked
			}
			paths = append(paths, v)
		}
		members = append(members, tunnelMemberView{LanePolicy: overrides[m.PeerID], SourceIPs: m.SourceIPs, Paths: paths,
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
			Direction:  sv.Direction(),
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
		ID:                  t.ID,
		Name:                t.Name,
		Enabled:             t.Enabled,
		State:               string(t.State),
		Mode:                t.Mode,
		Profile:             t.Profile,
		Routing:             t.Routing,
		RateBps:             int64(t.Policy.RateBps),
		MinReadyLanes:       t.Policy.MinReadyLanes,
		AdaptiveLanes:       t.Policy.AdaptiveLanes,
		TargetActiveLanes:   t.Policy.TargetActiveLanes,
		WarmStandbyLanes:    t.Policy.WarmStandbyLanes,
		MaxTotalLanes:       t.Policy.MaxTotalLanes,
		FailoverAfterSec:    int(t.Policy.FailoverAfter.D() / time.Second),
		FailbackAfterSec:    int(t.Policy.FailbackAfter.D() / time.Second),
		FailoverLoss:        t.Policy.FailoverLoss,
		AllowAmbiguousRetry: t.Policy.AllowAmbiguousRetry,
		Generation:          t.Generation,
		ReadyMembers:        t.ReadyMembers,
		TotalMembers:        t.TotalMembers,
		ActiveLanes:         t.ActiveLanes,
		StandbyLanes:        t.StandbyLanes,
		BytesUsed:           t.BytesUsed,
		QuotaBytes:          t.QuotaBytes,
		QuotaReset:          t.Policy.QuotaReset,
		QuotaExceeded:       t.QuotaExceeded,
		LastError:           t.LastError,
		UpdatedAt:           t.UpdatedAt.UTC().Format(time.RFC3339),
		Members:             members,
		Services:            services,
	}
}

func (s *Server) handleTunnelsList(w http.ResponseWriter, _ *http.Request, _ *authCtx) {
	w, send := holdReply(w)
	defer send() // after the unlocks
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	_, version, err := s.readConfigFile()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "read_config", "unable to load configuration revision")
		return
	}
	list := s.cfg.Node.Tunnels()
	views := make([]tunnelView, 0, len(list))
	for i := range list {
		views = append(views, s.toTunnelView(&list[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tunnels": views, "version": version})
}

// seconds bounds n first: a huge value must fail validation, not wrap.
func seconds(n int) config.Duration {
	return config.Duration(time.Duration(min(max(n, -1), 1<<30)) * time.Second)
}

func (s *Server) handleTunnelCreate(w http.ResponseWriter, r *http.Request, a *authCtx) {
	var req tunnelCreateReq
	if !decodeJSON(w, r, &req) {
		return
	}
	loaded, warnings, err := s.mutateConfigIfMatch(ifMatch(r), func(c *config.Config) error { return createCandidate(c, req) })
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	s.audit(r, a, "tunnel.create", req.ID)
	var created tunnelView
	list := s.cfg.Node.Tunnels()
	for i := range list {
		if list[i].ID == req.ID {
			created = s.toTunnelView(&list[i])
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
	w, send := holdReply(w)
	defer send() // after the unlocks
	s.restarts.mu.Lock()
	defer s.restarts.mu.Unlock()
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
			writeJSON(w, http.StatusOK, s.toTunnelView(&list[i]))
			return
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "tunnel not found")
}

func (s *Server) handleTunnelStop(w http.ResponseWriter, r *http.Request, a *authCtx) {
	w, send := holdReply(w)
	defer send() // after the unlocks
	s.restarts.mu.Lock()
	defer s.restarts.mu.Unlock()
	id := r.PathValue("tunnelId")
	if err := s.cfg.Node.StopTunnel(id); err != nil {
		if errors.Is(err, node.ErrTunnelNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "tunnel not found")
			return
		}
		s.internal(w, err)
		return
	}
	if j, ok := s.restarts.jobs[id]; ok {
		j.Retry = 0
		j.RetryAt = time.Time{}
		s.restarts.jobs[id] = j
		_ = s.restarts.save()
	}
	s.audit(r, a, "tunnel.stop", id)
	list := s.cfg.Node.Tunnels()
	for i := range list {
		if list[i].ID == id {
			writeJSON(w, http.StatusOK, s.toTunnelView(&list[i]))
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

func validateTunnelUpdateReq(req *tunnelUpdateReq) error {
	if req.MinReadyLanes != nil && *req.MinReadyLanes < 0 {
		return errors.New("minReadyLanes must be >= 0")
	}
	if req.TargetActiveLanes != nil && *req.TargetActiveLanes < 1 {
		return errors.New("targetActiveLanes must be >= 1")
	}
	if req.WarmStandbyLanes != nil && *req.WarmStandbyLanes < 0 {
		return errors.New("warmStandbyLanes must be >= 0")
	}
	if req.MaxTotalLanes != nil && *req.MaxTotalLanes < 0 {
		return errors.New("maxTotalLanes must be >= 0")
	}
	if req.QuotaBytes != nil && *req.QuotaBytes < 0 {
		return errors.New("quotaBytes must be >= 0")
	}
	if req.RateBps != nil && *req.RateBps < 0 {
		return errors.New("rateBps must be >= 0")
	}
	if req.Members != nil && len(*req.Members) == 0 {
		return errors.New("members cannot be empty")
	}
	if req.Services != nil && len(*req.Services) == 0 {
		return errors.New("services cannot be empty")
	}
	return nil
}

func (s *Server) handleTunnelUpdate(w http.ResponseWriter, r *http.Request, a *authCtx) {
	id := r.PathValue("tunnelId")
	var req tunnelUpdateReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Enabled != nil && ifMatch(r) == "" {
		writeError(w, 428, "precondition_required", "If-Match is required for enabled")
		return
	}
	loaded, warnings, err := s.mutateConfigIfMatch(ifMatch(r), func(c *config.Config) error { return updateCandidate(c, id, req) })
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	s.audit(r, a, "tunnel.update", id)
	var updated tunnelView
	list := s.cfg.Node.Tunnels()
	for i := range list {
		if list[i].ID == id {
			updated = s.toTunnelView(&list[i])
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
		cloned.Members = make([]config.TunnelMember, len(src.Members))
		for i, m := range src.Members {
			if m.Enabled != nil {
				v := *m.Enabled
				m.Enabled = &v
			}
			cloned.Members[i] = m
		}
		cloned.Services = make([]config.TunnelService, len(src.Services))
		for i := range src.Services {
			sv := src.Services[i]
			sv.Protocols = append([]string(nil), sv.Protocols...)
			sv.AllowedTargets = append([]string(nil), sv.AllowedTargets...)
			if sv.ProxyV2 != nil {
				proxy := *sv.ProxyV2
				sv.ProxyV2 = &proxy
			}
			cloned.Services[i] = sv
		}
		if len(req.NewPorts) > 0 {
			if len(req.NewPorts) != len(cloned.Services) {
				return &apiError{http.StatusUnprocessableEntity, "invalid_config", "newPorts length must match cloned tunnel service count"}
			}
			for i, p := range req.NewPorts {
				cloned.Services[i].Port = p
			}
		} else if req.NewPort > 0 && len(cloned.Services) > 0 {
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
			created = s.toTunnelView(&list[i])
			break
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"version":  loaded.Version,
		"tunnel":   created,
		"warnings": warnings,
	})
}

// mergeTunnelLists replaces list membership but retains fields that the panel
// cannot represent. Match by stable ID, never by position in a reordered list.
func mergeTunnelLists(cur *config.Tunnel, req *tunnelUpdateReq) {
	if req.Members != nil {
		old := make(map[string]config.TunnelMember, len(cur.Members))
		for _, m := range cur.Members {
			old[m.PeerID] = m
		}
		cur.Members = make([]config.TunnelMember, 0, len(*req.Members))
		for _, m := range *req.Members {
			next := old[m.PeerID]
			if m.InheritLanes {
				next.Lanes = nil
			} else if m.LanePolicy != nil {
				next.Lanes = m.LanePolicy
			}
			if m.SourceIPs != nil {
				next.SourceIPs = m.SourceIPs
			}
			next.PeerID, next.Role, next.Weight, next.Priority = m.PeerID, m.Role, m.Weight, m.Priority
			cur.Members = append(cur.Members, next)
		}
	}
	if req.Services != nil {
		old := make(map[string]config.TunnelService, len(cur.Services))
		for i := range cur.Services {
			sv := &cur.Services[i]
			old[sv.ID] = *sv
		}
		cur.Services = make([]config.TunnelService, 0, len(*req.Services))
		for _, sv := range *req.Services {
			next := old[sv.ID]
			if sv.Direction != "" || next.Direction() != "" {
				next.AllowedTargets = serviceTargets(sv)
			}
			next.ID, next.Kind, next.Bind, next.Port, next.TargetPort, next.Class = sv.ID, sv.Kind, sv.Bind, sv.Port, sv.TargetPort, sv.Class
			next.Protocols = append([]string(nil), sv.Protocols...)
			cur.Services = append(cur.Services, next)
		}
	}
}

func serviceTargets(sv tunnelServiceReq) []string {
	if sv.Direction == "" {
		return nil
	}
	if sv.Direction != "entry" && sv.Direction != "exit" || sv.Kind != "port" {
		return []string{"local://invalid"}
	}
	return []string{config.RelayTarget(sv.Direction, sv.TargetPort)}
}
func createCandidate(c *config.Config, req tunnelCreateReq) error {
	enabled := true
	tun := config.Tunnel{
		ID:      req.ID,
		Name:    req.Name,
		Enabled: &enabled,
		Mode:    req.Mode,
		Profile: req.Profile,
		Policy: config.TunnelPolicy{
			Routing:             req.Routing,
			MinReadyLanes:       req.MinReadyLanes,
			AdaptiveLanes:       req.AdaptiveLanes,
			TargetActiveLanes:   req.TargetActiveLanes,
			WarmStandbyLanes:    req.WarmStandbyLanes,
			MaxTotalLanes:       req.MaxTotalLanes,
			FailoverAfter:       seconds(req.FailoverAfterSec),
			FailbackAfter:       seconds(req.FailbackAfterSec),
			FailoverLoss:        req.FailoverLoss,
			AllowAmbiguousRetry: req.AllowAmbiguousRetry,
			Quota:               config.ByteSize(req.QuotaBytes),
			QuotaReset:          req.QuotaReset,
			RateBps:             config.ByteSize(req.RateBps),
		},
	}
	for _, m := range req.Members {
		tun.Members = append(tun.Members, config.TunnelMember{Lanes: m.LanePolicy, SourceIPs: m.SourceIPs,
			PeerID:   m.PeerID,
			Role:     m.Role,
			Weight:   m.Weight,
			Priority: m.Priority,
		})
	}
	for _, sv := range req.Services {
		tun.Services = append(tun.Services, config.TunnelService{
			AllowedTargets: serviceTargets(sv),
			ID:             sv.ID,
			Kind:           sv.Kind,
			Bind:           sv.Bind,
			Port:           sv.Port,
			TargetPort:     sv.TargetPort,
			Protocols:      sv.Protocols,
			Class:          sv.Class,
		})
	}

	c.SchemaVersion = 2
	c.Tunnels = append(c.Tunnels, tun)
	return nil
}
func updateCandidate(c *config.Config, id string, req tunnelUpdateReq) error {
	if err := validateTunnelUpdateReq(&req); err != nil {
		return &apiError{http.StatusUnprocessableEntity, "invalid_config", err.Error()}
	}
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
	if req.Enabled != nil {
		cur.Enabled = req.Enabled
	}
	if req.Name != nil {
		cur.Name = *req.Name
	}
	if req.Mode != nil {
		cur.Mode = *req.Mode
	}
	if req.Profile != nil {
		cur.Profile = *req.Profile
	}
	if req.Routing != nil {
		cur.Policy.Routing = *req.Routing
	}
	if req.MinReadyLanes != nil {
		cur.Policy.MinReadyLanes = *req.MinReadyLanes
	}
	if req.AdaptiveLanes != nil {
		cur.Policy.AdaptiveLanes = *req.AdaptiveLanes
	}
	if req.TargetActiveLanes != nil {
		cur.Policy.TargetActiveLanes = *req.TargetActiveLanes
	}
	if req.WarmStandbyLanes != nil {
		cur.Policy.WarmStandbyLanes = *req.WarmStandbyLanes
	}
	if req.MaxTotalLanes != nil {
		cur.Policy.MaxTotalLanes = *req.MaxTotalLanes
	}
	if req.FailoverAfterSec != nil {
		cur.Policy.FailoverAfter = seconds(*req.FailoverAfterSec)
	}
	if req.FailbackAfterSec != nil {
		cur.Policy.FailbackAfter = seconds(*req.FailbackAfterSec)
	}
	if req.FailoverLoss != nil {
		cur.Policy.FailoverLoss = *req.FailoverLoss
	}
	if req.AllowAmbiguousRetry != nil {
		cur.Policy.AllowAmbiguousRetry = *req.AllowAmbiguousRetry
	}
	if req.QuotaReset != nil {
		cur.Policy.QuotaReset = *req.QuotaReset
	}
	if req.QuotaBytes != nil {
		cur.Policy.Quota = config.ByteSize(*req.QuotaBytes)
	}
	if req.RateBps != nil {
		cur.Policy.RateBps = config.ByteSize(*req.RateBps)
	}
	mergeTunnelLists(&cur, &req)
	c.Tunnels[idx] = cur
	return nil
}
