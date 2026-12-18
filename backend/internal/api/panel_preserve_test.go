package api

import (
	"testing"

	"marmot/internal/config"
)

func TestPanelEditPreservesMemberAndServiceRestrictions(t *testing.T) {
	off, on := false, true
	cur := config.Tunnel{
		Members:  []config.TunnelMember{{PeerID: "old"}, {PeerID: "keep", SourceIPs: []string{"127.0.0.5"}, Enabled: &off, Quota: 199, RateBps: 20}},
		Services: []config.TunnelService{{ID: "old"}, {ID: "keep", Quota: 91, RateBps: 77, ProxyV2: &on, AllowedTargets: []string{"example.org"}}},
	}
	req := tunnelUpdateReq{
		Members:  &[]tunnelMemberReq{{PeerID: "keep", Weight: 9, Priority: 2}, {PeerID: "added", Weight: 2}},
		Services: &[]tunnelServiceReq{{ID: "keep", Port: 9012}, {ID: "added", Port: 9013}},
	}
	mergeTunnelLists(&cur, &req)
	m, sv := cur.Members[0], cur.Services[0]
	if len(m.SourceIPs) != 1 || m.SourceIPs[0] != "127.0.0.5" || m.PeerID != "keep" || m.IsEnabled() || m.Quota != 199 || m.RateBps != 20 || m.Weight != 9 || m.Priority != 2 {
		t.Fatalf("member restrictions lost: %+v", m)
	}
	(*req.Members)[0].SourceIPs = []string{}
	mergeTunnelLists(&cur, &req)
	if len(cur.Members[0].SourceIPs) != 0 || cur.Members[0].Quota != 199 {
		t.Fatal("explicit reset lost limits")
	}
	if sv.ID != "keep" || sv.Port != 9012 || sv.Quota != 91 || sv.RateBps != 77 || sv.ProxyV2 == nil || !*sv.ProxyV2 || len(sv.AllowedTargets) != 1 || sv.AllowedTargets[0] != "example.org" {
		t.Fatalf("service restrictions lost: %+v", sv)
	}
	if !cur.Members[1].IsEnabled() || cur.Members[1].Quota != 0 || cur.Services[1].ProxyV2 != nil || len(cur.Services[1].AllowedTargets) != 0 {
		t.Fatal("new ID inherited unrelated settings")
	}
}
