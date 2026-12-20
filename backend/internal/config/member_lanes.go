package config

// LaneOverride replaces the tunnel defaults for one peer.
type LaneOverride struct {
	Active   int  `json:"active" toml:"active"`
	Warm     int  `json:"warm" toml:"warm"`
	Ready    int  `json:"ready" toml:"ready"`
	Adaptive bool `json:"adaptive" toml:"adaptive"`
}

// Valid bounds the number of paths started per peer by a fleet plan.
func (l LaneOverride) Valid() bool {
	return l.Ready >= 1 && l.Ready <= l.Active && l.Active <= 64 && l.Warm >= 0 && l.Warm <= 64-l.Active && (!l.Adaptive || l.Active >= 2)
}

// EffectivePolicy keeps routing and accounting scoped to the tunnel.
func (m *TunnelMember) EffectivePolicy(base TunnelPolicy) TunnelPolicy {
	if l := m.Lanes; l != nil {
		base.MinReadyLanes, base.TargetActiveLanes = l.Ready, l.Active
		base.WarmStandbyLanes, base.MaxTotalLanes = l.Warm, l.Warm+l.Active
		base.AdaptiveLanes = l.Adaptive
	}
	return base
}

// PolicyFor returns the lane settings of a single session's peer.
func (t *Tunnel) PolicyFor(peer string) TunnelPolicy {
	for i := range t.Members {
		if t.Members[i].PeerID == peer {
			return t.Members[i].EffectivePolicy(t.Policy)
		}
	}
	return t.Policy
}
