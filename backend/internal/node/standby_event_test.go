package node

import (
	"testing"
	"time"

	"marmot/internal/config"
)

func TestStandbyCleanDisconnect(t *testing.T) {
	for _, tc := range []struct {
		name     string
		priority int
		standby  bool
		want     uint64
	}{
		{"primary disconnect", 0, true, 1},
		{"secondary disconnect", 2, true, 0},
		{"equal priority", 1, true, 0},
		{"no backup", 0, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := &Node{guards: map[memberKey]*exitGuard{}, events: newEventBus()}
			tun := &guardedTunnel{id: "edge", policy: config.TunnelPolicy{Routing: "standby", FailbackAfter: config.Duration(20 * time.Second)}}
			tun.exits = []exitView{{peer: "first", ready: true, priority: tc.priority}, {peer: "second", ready: tc.standby, priority: 1}}
			v := &tun.exits[0]
			var best *exitView
			if tc.standby {
				best = &tun.exits[1]
			}
			now := time.Now()
			n.judgeExit(tun, v, best, now)
			v.ready = false
			n.judgeExit(tun, v, best, now.Add(time.Second))
			if len(n.events.snapshotCounts()) != 0 {
				t.Fatal("temporary stall")
			}
			n.judgeExit(tun, v, best, now.Add(time.Second+downHold))
			n.judgeExit(tun, v, best, now.Add(2*time.Second+downHold))
			if got := n.events.snapshotCounts()[EventFailover]; got != tc.want {
				t.Fatal("transfer events", got)
			}
		})
	}
}
