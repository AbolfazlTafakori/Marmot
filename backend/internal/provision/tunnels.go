package provision

import (
	"errors"
	"slices"

	"marmot/internal/core"
)

// FleetService is scoped to its tunnel. Listener ports share a host namespace.
type FleetService struct {
	ID         string `json:"id"`
	ListenPort uint16 `json:"listenPort"`
	TargetPort uint16 `json:"targetPort"`
	Protocol   string `json:"protocol,omitempty"`
}

// FleetTunnel adds an independent route policy on the same hosts.
type FleetTunnel struct {
	ID       string         `json:"id"`
	Routing  string         `json:"routing,omitempty"`
	Lanes    *LanePolicy    `json:"lanes,omitempty"`
	Services []FleetService `json:"services"`
}

// TunnelCount counts only routes that will be installed.
func (p Plan) TunnelCount() int {
	if p.OmitPrimary {
		return len(p.Tunnels)
	}
	return 1 + len(p.Tunnels)
}
func (p Plan) allTunnels() []FleetTunnel {
	if p.OmitPrimary {
		return p.Tunnels
	}
	app := FleetService{ID: "app", ListenPort: p.ListenPort, TargetPort: p.TargetPort}
	return append([]FleetTunnel{{ID: p.ID, Services: append([]FleetService{app}, p.Services...)}}, p.Tunnels...)
}

func (p Plan) validateServices(ports map[uint16]bool) error {
	if p.OmitPrimary && (len(p.Services) > 0 || len(p.Tunnels) == 0) {
		return errors.New("need a remaining tunnel and no primary services")
	}
	if p.TunnelCount() > 32 {
		return errors.New("maximum 32 tunnels per group")
	}
	ids := map[string]bool{}
	targets := map[uint16]bool{}
	if p.OmitPrimary {
		ids[p.ID] = true
	}
	count := 0
	for _, t := range p.allTunnels() {
		if _, err := core.ParseNodeID(t.ID); err != nil || ids[t.ID] || len(t.Services) == 0 {
			return errors.New("invalid or duplicate tunnel ID or empty services")
		}
		ids[t.ID] = true
		if !slices.Contains([]string{"", "standby", "balanced", "low_latency"}, t.Routing) || t.Lanes != nil && !t.Lanes.Valid() {
			return errors.New("invalid tunnel policy")
		}
		seen := map[string]bool{}
		for _, sv := range t.Services {
			count++
			if count > 128 {
				return errors.New("maximum 128 services per group")
			}
			if _, err := core.ParseNodeID(sv.ID); err != nil || seen[sv.ID] || !slices.Contains([]string{"", "tcp", "udp", "tcp+udp"}, sv.Protocol) {
				return errors.New("invalid service ID or protocol")
			}
			seen[sv.ID] = true

			a, b := sv.ListenPort, sv.TargetPort
			if a < 1024 || b < 1024 || ports[a] || a == b || ports[b] && !targets[b] {
				return errors.New("invalid or conflicting service ports")
			}
			ports[a], ports[b], targets[b] = true, true, true
		}
	}
	return nil
}
