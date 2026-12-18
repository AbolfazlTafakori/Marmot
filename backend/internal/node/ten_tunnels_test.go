package node

import (
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

// Ten scopes on each ingress. Scope zero covers the complete 3x3 mesh.
// The others rotate between two exits to exercise overlapping membership.
func TestTenTunnelsThreeByThreeReload(t *testing.T) {
	if testing.Short() {
		t.Skip("six-node reload lab")
	}
	const count = 10
	var nodes [6]*Node
	var keys [6]*crypto.Identity
	var listeners [3][2]uint16
	var users [3][count]uint16
	var targets [count]uint16
	var configs [6]string
	var release [6]func()
	for j := range count {
		targets[j] = startTaggedTCPEcho(t, fmt.Sprintf("%02d", j))
	}
	for n := range keys {
		keys[n], _ = crypto.GenerateIdentity()
	}
	for n := 5; n >= 0; n-- {
		reserve, free := labPorts(t)
		release[n] = free
		txt := fmt.Sprintf(`schema_version = 2
[node]
id = "node-%d"
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
`, n)
		if n >= 3 {
			for lane := range 2 {
				port := reserve()
				listeners[n-3][lane] = port
				txt += fmt.Sprintf("[[transport_listen]]\ntransport = \"tcp\"\nport = %d\n", port)
			}
		}
		for k := range 3 {
			peer := k
			if n < 3 {
				peer += 3
			}
			txt += fmt.Sprintf("[[peers]]\nid = \"node-%d\"\npublic_key = %q\n", peer, config.FormatPublicKey(keys[peer].PublicKey()))
			if n < 3 {
				txt += fmt.Sprintf(`ipv4_pool = ["127.0.0.1"]
[[peers.endpoints]]
transport = "tcp"
ports = [%d,%d]
`, listeners[k][0], listeners[k][1])
			}
		}
		for j, target := range targets {
			txt += fmt.Sprintf(`[[tunnels]]
id = "scope-%d"
mode = "relay"
[tunnels.policy]
target_active_lanes = 2
max_total_lanes = 2
`, j)
			for k := range 3 {
				if j > 0 && (k+j+n)%3 == 0 {
					continue
				}
				peer, role := k, "entry"
				if n < 3 {
					peer += 3
					role = "exit"
				}
				txt += fmt.Sprintf("[[tunnels.members]]\npeer_id = \"node-%d\"\nrole = %q\n", peer, role)
				if n < 3 {
					txt += fmt.Sprintf("source_ips = [\"127.0.0.%d\"]\n", 20+j)
				}
			}
			port := reserve()
			if n < 3 {
				users[n][j] = port
			}
			txt += fmt.Sprintf("[[tunnels.services]]\nid = \"svc\"\nkind = \"port\"\nport = %d\ntarget_port = %d\nprotocols = [\"tcp\"]\n", port, target)
		}
		configs[n] = txt
	}
	for n := 5; n >= 0; n-- {
		release[n]()
		nodes[n] = startTestNode(t, configs[n], keys[n])
	}
	var streams []net.Conn
	for i, ports := range users {
		waitPhase06(t, 15*time.Second, func() bool {
			ts := nodes[i].Tunnels()
			for _, s := range ts {
				var j int
				if _, err := fmt.Sscanf(s.ID, "scope-%d", &j); err != nil {
					t.Fatal(err)
				}
				for _, m := range s.Members {
					for _, path := range m.Paths {
						host, _, err := net.SplitHostPort(path.Path.Meta.Local)
						if err != nil || host != fmt.Sprintf("127.0.0.%d", 20+j) {
							t.Fatalf("source mismatch %s %s %s", s.ID, m.PeerID, path.Path.Meta.Local)
						}
					}
				}

				if s.ReadyMembers != len(s.Members) || s.ActiveLanes < 2*len(s.Members) {
					return false
				}
			}
			return len(ts) == count
		})
		for _, port := range ports {
			c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 3*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = c.Close() })
			streams = append(streams, c)
		}
	}
	for rev := 0; rev <= 100; rev++ {
		if rev > 0 {
			n := rev % 3
			cfg := parseNodeCfg(t, configs[n])
			cfg.Tunnels[rev%count].Name = fmt.Sprintf("rev-%d", rev)
			if err := nodes[n].Reload(cfg); err != nil {
				t.Fatal(err)
			}
		}
		for k, c := range streams {
			_ = c.SetDeadline(time.Now().Add(3 * time.Second))
			msg := fmt.Sprintf("%02d-%03d", k, rev)
			if _, err := io.WriteString(c, msg); err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf("%02d%s", k%count, msg)
			buf := make([]byte, len(want))
			if _, err := io.ReadFull(c, buf); err != nil || string(buf) != want {
				t.Fatalf("stream=%d revision=%d received=%q err=%v", k, rev, buf, err)
			}
		}
	}
	t.Log("3x3, 10 tunnels per entry, 30 persistent TCP connections, 100 live reloads, 3030 verified replies")
}

func TestMemberSourceIsolation(t *testing.T) {
	peer := []string{"127.0.0.2", "2001:db8::1"}
	member := []string{"127.0.0.3"}
	got := memberSources(peer, member)
	if len(got) != 2 || got[0] != member[0] || got[1] != peer[1] {
		t.Fatal(got)
	}
	got[0] = "changed"
	if member[0] != "127.0.0.3" || peer[0] != "127.0.0.2" {
		t.Fatal("mutated shared source list")
	}
	prev := config.Tunnel{Members: []config.TunnelMember{{PeerID: "peer", SourceIPs: member}}}
	next := config.Tunnel{Members: []config.TunnelMember{{PeerID: "peer", SourceIPs: peer}}}
	if tunnelHotUpdatable(&prev, &next) {
		t.Fatal("changed sources must invalidate cached routes")
	}
}
