package node

import (
	"marmot/internal/config"
	"marmot/internal/session"
)

// meetsMinimum never combines different sessions to admit a new flow.
func meetsMinimum(st session.ConnStats, minimum int) bool {
	if minimum <= 0 {
		return st.Ready
	}
	return laneHealth(st, config.TunnelPolicy{MinReadyLanes: minimum}).ready
}

type sessionHealth struct {
	active, standby int
	ready, onTarget bool
}

// A stream can fail over only within its own session. Counts from different
// generations or directions must never combine to satisfy a lane target.
func laneHealth(st session.ConnStats, policy config.TunnelPolicy) sessionHealth {
	var h sessionHealth
	if !st.Ready {
		return h
	}
	for i := range st.Paths {
		p := &st.Paths[i]
		if p.Draining || p.Suspect {
			continue
		}
		if p.Active {
			h.active++
		} else {
			h.standby++
		}
	}
	h.ready = h.active > 0 && h.active+h.standby >= policy.MinReadyLanes
	h.onTarget = h.ready && h.standby >= policy.WarmStandbyLanes && (policy.AdaptiveLanes || h.active >= policy.TargetActiveLanes)
	return h
}
