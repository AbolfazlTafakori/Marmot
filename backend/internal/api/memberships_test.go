package api

import (
	"net/http"
	"strings"
	"testing"

	"marmot/internal/config"
	"marmot/internal/node"
)

func TestMembershipBatchGuards(t *testing.T) {
	c := &config.Config{}
	var live []node.TunnelStatus
	for _, id := range []string{"a", "b"} {
		c.Tunnels = append(c.Tunnels, config.Tunnel{ID: id, Members: []config.TunnelMember{{PeerID: "first", Role: "exit", Weight: 7}, {PeerID: "backup", Role: "exit", Quota: 100}}})
		live = append(live, node.TunnelStatus{ID: id, Enabled: true, Members: []node.TunnelMemberStatus{{PeerID: "backup", Role: "exit", Enabled: true, Ready: true, Lanes: 1}}})
	}
	off := false
	req := membershipRequest{Enabled: &off, TunnelIDs: []string{"a", "b"}}
	backup := &live[1].Members[0]
	valid := *backup
	for _, change := range []func(){func() { backup.Ready = false }, func() { backup.Role = "relay" }, func() { backup.Enabled = false }, func() { backup.Lanes = 0 }, func() { backup.BytesUsed = 100 }} {
		change()
		if applyMemberships(c, "first", req, live) == nil || c.Tunnels[0].Members[0].Enabled != nil {
			t.Fatal("unsafe or partial update")
		}
		*backup = valid
	}
	for _, ids := range [][]string{nil, {"a", "a"}, {"a", "missing"}} {
		if applyMemberships(c, "first", membershipRequest{Enabled: &off, TunnelIDs: ids}, live) == nil {
			t.Fatal(ids)
		}
	}
	if err := applyMemberships(c, "first", req, live); err != nil {
		t.Fatal(err)
	}
	for _, tun := range c.Tunnels {
		if tun.Members[0].IsEnabled() || tun.Members[0].Weight != 7 || !tun.Members[1].IsEnabled() {
			t.Fatal(tun)
		}
	}
	off = true
	if c.Tunnels[0].Members[0].IsEnabled() {
		t.Fatal("pointer alias")
	}
	if err := applyMemberships(c, "first", req, nil); err != nil || !c.Tunnels[1].Members[0].IsEnabled() {
		t.Fatal(err)
	}
}

func TestMembershipRevision(t *testing.T) {
	f := newFixture(t)
	c := f.login("root", ownerPassword)
	peer := setupR02Peer(t, f, c)
	var created struct {
		Version string `json:"version"`
	}
	if code := c.do(http.MethodPost, "/api/v1/tunnels", map[string]any{
		"id": "maint", "mode": "relay", "members": []map[string]any{{"peerId": peer, "role": "exit", "weight": 10}},
		"services": []map[string]any{{"id": "svc", "kind": "port", "port": freePort(t), "targetPort": 8080, "protocols": []string{"tcp"}}},
	}, &created); code != 201 {
		t.Fatal(code)
	}
	for _, tc := range []struct {
		revision string
		enabled  string
		want     int
	}{{"", "false", 428}, {"stale", "false", 409}, {created.Version, "false", 409}, {created.Version, "true", 200}} {
		req, err := http.NewRequest(http.MethodPut, f.ts.URL+"/api/v1/peers/"+peer+"/memberships", strings.NewReader(`{"tunnelIds":["maint"],"enabled":`+tc.enabled+`}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", c.csrf)
		req.Header.Set("If-Match", tc.revision)
		resp, err := c.hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Fatalf("got %d want %d", resp.StatusCode, tc.want)
		}
	}
}
