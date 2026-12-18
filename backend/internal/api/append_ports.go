package api

import (
	"fmt"
	"net/http"
	"slices"

	"marmot/internal/config"
)

type portAddition struct {
	Port     uint16 `json:"port"`
	Target   uint16 `json:"targetPort"`
	Protocol string `json:"protocol"`
}

// Only append loopback services. The same transaction validates listener
// conflicts across tunnels and preserves fields omitted by the panel.
func appendPorts(c *config.Config, id string, items []portAddition) error {
	if len(items) == 0 || len(items) > 128 {
		return &apiError{422, "invalid_count", "select 1 to 128 ports"}
	}
	for i := range c.Tunnels {
		t := &c.Tunnels[i]
		if t.ID != id {
			continue
		}
		added := make([]config.TunnelService, 0, len(items))
		ids := make(map[string]bool, len(t.Services))
		used := make(map[string]bool)
		for j := range t.Services {
			sv := &t.Services[j]
			ids[sv.ID] = true
			for _, p := range sv.Protocols {
				used[fmt.Sprintf("%d-%s", sv.Port, p)] = true
			}
		}
		for _, item := range items {
			if item.Port == 0 || item.Target == 0 || !slices.Contains([]string{"tcp", "udp", "both"}, item.Protocol) {
				return &apiError{422, "invalid_port", "expected nonzero ports and tcp, udp or both"}
			}
			protocols := []string{item.Protocol}
			if item.Protocol == "both" {
				protocols = []string{"tcp", "udp"}
			}
			for _, p := range protocols {
				k := fmt.Sprintf("%d-%s", item.Port, p)
				if used[k] {
					return &apiError{409, "duplicate_port", "already forwarded: " + k}
				}
				used[k] = true
			}
			base := fmt.Sprintf("port-%d-%s", item.Port, item.Protocol)
			name := base
			for suffix := 2; ids[name]; suffix++ {
				name = fmt.Sprintf("%s-%d", base, suffix)
			}
			ids[name] = true
			added = append(added, config.TunnelService{ID: name, Kind: "port", Bind: "127.0.0.1", Port: item.Port, TargetPort: item.Target, Protocols: protocols, Class: "tunneled"})
		}
		t.Services = append(t.Services, added...)
		return nil
	}
	return &apiError{404, "not_found", "tunnel not found"}
}

func (s *Server) handleAppendPorts(w http.ResponseWriter, r *http.Request, a *authCtx) {
	id := r.PathValue("tunnelId")
	rev := r.Header.Get("If-Match")
	if rev == "" {
		writeError(w, 428, "revision_required", "send the reviewed revision")
		return
	}
	var req struct {
		Ports []portAddition `json:"ports"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	loaded, warnings, err := s.mutateConfigIfMatch(rev, func(c *config.Config) error { return appendPorts(c, id, req.Ports) })
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	s.audit(r, a, "tunnel.ports.append", id)
	writeJSON(w, 200, map[string]any{"version": loaded.Version, "warnings": append([]string{}, warnings...)})
}
