package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strings"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/node"
	"marmot/internal/store"
)

// sessionPath is the status type of one path, named here for brevity.
type sessionPath = node.PathStatus

func peerViewOf(p config.Peer, health map[string]node.PeerStatus) peerView {
	v := peerView{ID: p.ID, PublicKey: p.PublicKey, Weight: p.Weight, SourceIPs: p.SourceIPs, IPv4Pool: p.IPv4Pool, IPv6Pool: p.IPv6Pool,
		IPv6Subnet: p.IPv6Subnet, Endpoints: []endpointView{}}
	if p.Quota > 0 {
		v.QuotaBytes = uint64(p.Quota)
	}
	if p.RateBps > 0 {
		v.RateBps = int64(p.RateBps)
	}
	for _, e := range p.Endpoints {
		ev := endpointView{Transport: e.Transport, Direction: e.Direction, Family: e.Family, Options: maps.Clone(e.Options)}
		delete(ev.Options, "ech_key")
		if ev.Direction == "" {
			ev.Direction = "outbound"
		}
		if e.HopInterval != 0 {
			ev.HopInterval = e.HopInterval.D().String()
		}
		for _, port := range e.Ports {
			ev.Ports = append(ev.Ports, int(port))
		}
		if !e.PortRange.IsZero() {
			ev.PortRange = fmt.Sprintf("%d-%d", e.PortRange.Lo, e.PortRange.Hi)
		}
		v.Endpoints = append(v.Endpoints, ev)
	}
	if st, ok := health[p.ID]; ok {
		h := healthOf(st)
		v.Health = &h
	}
	return v
}

func (s *Server) healthByPeer() map[string]node.PeerStatus {
	m := map[string]node.PeerStatus{}
	for _, p := range s.cfg.Node.Snapshot().Peers {
		m[string(p.ID)] = p
	}
	return m
}

func visiblePeer(a *authCtx, v peerView) peerView {
	if a.admin.Role == store.RoleViewer {
		for i := range v.Endpoints {
			v.Endpoints[i].Options = stripSecretOpts(v.Endpoints[i].Options)
		}
	}
	return v
}
func (s *Server) handlePeersList(w http.ResponseWriter, r *http.Request, a *authCtx) {
	health := s.healthByPeer()
	out := []peerView{}
	peers := s.cfg.Node.Config().Peers
	for i := range peers {
		out = append(out, visiblePeer(a, peerViewOf(peers[i], health)))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePeerGet(w http.ResponseWriter, r *http.Request, a *authCtx) {
	id := r.PathValue("peerId")
	peers := s.cfg.Node.Config().Peers
	for i := range peers {
		if peers[i].ID == id {
			writeJSON(w, http.StatusOK, visiblePeer(a, peerViewOf(peers[i], s.healthByPeer())))
			return
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "no such peer")
}

// peerFromView converts an API peer to config; config validation checks
// the values.
func peerFromView(v peerView) (config.Peer, error) {
	p := config.Peer{
		ID:        v.ID,
		PublicKey: v.PublicKey,
		Weight:    v.Weight,
		Quota:     config.ByteSize(v.QuotaBytes),
		RateBps:   config.ByteSize(v.RateBps),
		SourceIPs: v.SourceIPs, IPv4Pool: v.IPv4Pool,
		IPv6Pool:   v.IPv6Pool,
		IPv6Subnet: v.IPv6Subnet,
	}
	for i, e := range v.Endpoints {
		path := fmt.Sprintf("endpoints[%d]", i)
		ce := config.Endpoint{Transport: e.Transport, Direction: e.Direction, Family: e.Family, Options: e.Options}
		if e.HopInterval != "" {
			if err := ce.HopInterval.UnmarshalText([]byte(e.HopInterval)); err != nil {
				return p, invalidField(path+".hopInterval", err.Error())
			}
		}
		for _, port := range e.Ports {
			if port < 1 || port > 65535 {
				return p, invalidField(path+".ports", "ports must be 1..65535")
			}
			ce.Ports = append(ce.Ports, uint16(port))
		}
		if e.PortRange != "" {
			if err := ce.PortRange.UnmarshalText([]byte(e.PortRange)); err != nil {
				return p, invalidField(path+".portRange", err.Error())
			}
		}
		p.Endpoints = append(p.Endpoints, ce)
	}
	return p, nil
}

// handlePeerCreate adds a peer given directly or as a join token.
func (s *Server) handlePeerCreate(w http.ResponseWriter, r *http.Request, a *authCtx) {
	raw := json.RawMessage{}
	if !decodeJSON(w, r, &raw) {
		return
	}
	var peer config.Peer
	var probe struct {
		JoinToken string `json:"joinToken"`
	}
	_ = json.Unmarshal(raw, &probe)
	if probe.JoinToken != "" {
		var jr joinRequest
		_ = json.Unmarshal(raw, &jr)
		p, err := parseJoinToken(jr.JoinToken, jr.Weight)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_token", err.Error())
			return
		}
		peer = p
	} else {
		var v peerView
		dec := json.NewDecoder(bytes.NewReader(raw))
		if err := dec.Decode(&v); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		p, err := peerFromView(v)
		if err != nil {
			s.writeConfigError(w, err)
			return
		}
		peer = p
	}
	loaded, warnings, err := s.mutateConfig(func(c *config.Config) error {
		for i := range c.Peers {
			p := &c.Peers[i]
			if p.ID == peer.ID {
				return &apiError{http.StatusConflict, "conflict", "a peer with this id already exists"}
			}
			if !config.IsPendingPublicKey(peer.PublicKey) && p.PublicKey == peer.PublicKey {
				return &apiError{http.StatusConflict, "conflict", "peer " + p.ID + " already uses this public key"}
			}
		}
		c.Peers = append(c.Peers, peer)
		return nil
	})
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	s.audit(r, a, "peer.add", peer.ID)
	s.writePeer(w, http.StatusCreated, loaded.Config, peer.ID, warnings)
}

func (s *Server) writePeer(w http.ResponseWriter, status int, c *config.Config, id string, warnings []string) {
	for i := range c.Peers {
		if c.Peers[i].ID == id {
			v := peerViewOf(c.Peers[i], s.healthByPeer())
			v.Warnings = warnings
			writeJSON(w, status, v)
			return
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "no such peer")
}

func editPeer(c *config.Config, v peerView) error {
	id := v.ID
	peer, err := peerFromView(v)
	if err != nil {
		return err
	}
	for i := range c.Peers {
		if c.Peers[i].ID == id {
			if v.SourceIPs == nil {
				peer.SourceIPs = c.Peers[i].SourceIPs
			}
			c.Peers[i] = peer
			return nil
		}
	}
	return &apiError{http.StatusNotFound, "not_found", "no such peer"}
}
func (s *Server) handlePeerUpdate(w http.ResponseWriter, r *http.Request, a *authCtx) {
	id := r.PathValue("peerId")
	var v peerView
	if !decodeJSON(w, r, &v) {
		return
	}
	if v.ID == "" {
		v.ID = id
	}
	if v.ID != id {
		writeError(w, http.StatusBadRequest, "bad_request", "the id in the body differs from the URL; delete and re-add to rename")
		return
	}
	loaded, warnings, err := s.mutateConfigIfMatch(r.Header.Get("If-Match"), func(c *config.Config) error { return editPeer(c, v) })
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	w.Header().Set("ETag", `"`+loaded.Version+`"`)
	s.audit(r, a, "peer.update", id)
	s.writePeer(w, http.StatusOK, loaded.Config, id, warnings)
}

// handlePeerDelete removes a peer; the reload closes its sessions at once.
// A peer still named in steering.port_peers is refused by validation, so
// a restricted port never silently opens to every peer.
func (s *Server) handlePeerDelete(w http.ResponseWriter, r *http.Request, a *authCtx) {
	id := r.PathValue("peerId")
	if _, err := core.ParseNodeID(id); err != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such peer")
		return
	}
	_, _, err := s.mutateConfig(func(c *config.Config) error {
		for i := range c.Peers {
			if c.Peers[i].ID == id {
				c.Peers = append(c.Peers[:i], c.Peers[i+1:]...)
				return nil
			}
		}
		return &apiError{http.StatusNotFound, "not_found", "no such peer"}
	})
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	s.audit(r, a, "peer.delete", strings.ToLower(id))
	w.WriteHeader(http.StatusNoContent)
}
