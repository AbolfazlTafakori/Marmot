package api

import (
	"testing"

	"marmot/internal/store"
)

func TestCarrierTrialRoles(t *testing.T) {
	f := newFixture(t)
	o := f.login("root", ownerPassword)
	p := qaPeer(t, o)
	path := "/api/v1/peers/" + p.ID + "/trials"
	for _, role := range []store.Role{store.RoleViewer, store.RoleOperator, store.RoleOwner} {
		f.addAdmin(string(role), ownerPassword, role)
		c := f.login(string(role), ownerPassword)
		want := []int{200, 403, 422, 204}
		if role == store.RoleViewer {
			want = []int{403, 403, 403, 403}
		}
		if role == store.RoleOwner {
			want[1] = 200
		}
		for i, m := range []string{"GET", "PUT", "POST", "DELETE"} {
			body := map[string]any{"low": 39000, "high": 39031, "enabled": true}
			if m == "POST" {
				delete(body, "enabled")
				body["direction"] = "both"
				body["carriers"] = []string{"tcp"}
			}
			if got := c.do(m, path, body, nil); got != want[i] {
				t.Fatal(role, m, got)
			}
		}
	}
	c := f.node.Config()
	if trialPort(c, int(f.userPrt)) || trialPort(c, 22) {
		t.Fatal("protected port")
	}
	for _, p := range c.TransportListen {
		if trialPort(c, int(p.Port)) {
			t.Fatal("listener")
		}
	}
	if e := o.do("PUT", path, map[string]any{"enabled": true, "low": 39000, "high": 40000}, nil); e != 422 {
		t.Fatal("oversized permission")
	}
}
