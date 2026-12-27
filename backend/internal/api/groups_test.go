package api

import (
	"bytes"
	"os"
	"testing"

	"marmot/internal/config"
	"marmot/internal/store"
)

func TestGroupChanges(t *testing.T) {
	f := newFixture(t)
	f.addAdmin("tech", ownerPassword, store.RoleOperator)
	op := f.login("tech", ownerPassword)
	orig, _ := os.ReadFile(f.cfgPath)
	doc, _ := readTree(orig)
	row := doc["transport_listen"].([]map[string]any)[0]
	opts := asTable(row["options"])
	opts["future_option"] = "kept"
	row["options"] = opts
	data, _ := encodeTree(doc)
	if err := os.WriteFile(f.cfgPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	rev := config.Version(data)
	change := func(group, key string, val any, status int) {
		body := map[string]any{"values": map[string]any{key: val}}
		sectionCall(t, op, "POST", group, rev, body, status)
		if status != 200 {
			return
		}
		sectionCall(t, op, "PUT", group, rev, body, 200)
		saved, _ := os.ReadFile(f.cfgPath)
		rev = config.Version(saved)
		if !bytes.Contains(saved, []byte("future_option")) {
			t.Fatal("unrelated field lost")
		}
		tree, _ := readTree(saved)
		if _, exists := asTable(tree[group])[key]; exists != (val != nil) {
			t.Fatal("reset failed", key)
		}
	}
	change("session", "version", 1, 422)
	change("session", "rotate_bytes", "3KiB", 422)
	change("session", "rotate_bytes", "4MiB", 200)
	change("session", "rotate_bytes", nil, 200)
	change("fec", "data_shards", 12, 200)
	change("relay", "allow_transit", true, 200)
	change("relay", "routes", []any{map[string]any{"target": "remote", "hops": []string{"missing"}}}, 422)
	change("local", "ipv4_pool", []string{"192.0.2.111"}, 422)
	change("local", "ipv4_pool", []string{"127.0.0.1"}, 200)
	change("panel_integration", "preserve_client_ip", "proxy_v2", 422)
	change("panel_integration", "target_host", "localhost", 200)
	change("socks5", "listen", "0.0.0.0:1080", 422)
	change("socks5", "direct_domains", []string{"test.org"}, 200)
	change("telemetry", "log_level", "warn", 200)
}

func TestMemberLaneMerge(t *testing.T) {
	tun := config.Tunnel{Members: []config.TunnelMember{{PeerID: "exit"}}}
	members := []tunnelMemberReq{{PeerID: "exit", LanePolicy: &config.LaneOverride{Active: 2, Ready: 1, Warm: 1, Adaptive: true}}}
	update := &tunnelUpdateReq{Members: &members}
	mergeTunnelLists(&tun, update)
	members[0].LanePolicy = nil
	mergeTunnelLists(&tun, update)
	if tun.Members[0].Lanes == nil || !tun.Members[0].Lanes.Valid() {
		t.Fatal("missing member override")
	}
	members[0].InheritLanes = true
	mergeTunnelLists(&tun, update)
	if tun.Members[0].Lanes != nil {
		t.Fatal("cannot restore inheritance")
	}
}
