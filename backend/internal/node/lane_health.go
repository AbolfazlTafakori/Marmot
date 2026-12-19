package node

import (
	"marmot/internal/config"
	"marmot/internal/session"
)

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
	h.ready = h.active > 0
	h.onTarget = h.ready && h.active+h.standby >= policy.MinReadyLanes && (policy.AdaptiveLanes || h.active >= policy.TargetActiveLanes)
	return h
}
