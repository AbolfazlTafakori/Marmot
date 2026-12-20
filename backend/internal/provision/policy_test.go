package provision

import (
	"encoding/json"
	"testing"

	"marmot/internal/config"
)

func TestFleetPolicy(t *testing.T) {
	d := genDeployment(t)
	for _, routing := range []string{"", "standby", "low_latency", "balanced"} {
		d.Plan.Routing = routing
		if routing != "" {
			d.Plan.Lanes = &LanePolicy{Active: 4, Warm: 2, Ready: 2, Adaptive: true}
		}
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		var saved Deployment
		if err = json.Unmarshal(raw, &saved); err != nil {
			t.Fatal(err)
		}
		if err = saved.Plan.Validate(""); err != nil {
			t.Fatal(err)
		}
		for _, slot := range []int{0, 6} {
			layouts, e := saved.Plan.compileSlot(slot)
			if e != nil {
				t.Fatal(e)
			}
			for _, h := range saved.Order() {
				data, e := saved.Plan.render(h, saved.Keys, layouts[h.ID])
				if e != nil {
					t.Fatal(e)
				}
				parsed, e := config.Parse(data)
				if e != nil {
					t.Fatal(e)
				}
				policy := parsed.Config.Tunnels[0].Policy
				if routing == "" {
					if policy.Routing != "standby" || policy.TargetActiveLanes != 2 || policy.MaxTotalLanes != 2 || policy.AdaptiveLanes {
						t.Fatal(policy)
					}
				} else if policy.Routing != routing || policy.TargetActiveLanes != 4 || policy.WarmStandbyLanes != 2 || policy.MaxTotalLanes != 6 || policy.MinReadyLanes != 2 || !policy.AdaptiveLanes {
					t.Fatal(policy)
				}
			}
		}
	}
	for _, bad := range []LanePolicy{{}, {Active: 1, Ready: 2}, {Active: 64, Warm: 1, Ready: 1}, {Active: 2, Warm: -1, Ready: 1}, {Active: 1, Warm: 1, Ready: 1, Adaptive: true}} {
		d.Plan.Lanes = &bad
		if d.Plan.Validate("") == nil {
			t.Fatal(bad)
		}
	}
	d.Plan.Lanes = nil
	d.Plan.Routing = "invalid"
	if d.Plan.Validate("") == nil {
		t.Fatal("unknown routing")
	}
}
