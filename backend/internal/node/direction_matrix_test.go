package node

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/session"
	"marmot/internal/steering"
)

// TestDialDirectionMatrix pins each exit in turn. Only one side is given
// endpoints, so the public service cannot silently use a reverse dial.
func TestDialDirectionMatrix(t *testing.T) {
	for _, shape := range [][2]int{{1, 3}, {3, 1}, {3, 3}} {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("%dx%d/reverse=%t", shape[0], shape[1], reverse), func(t *testing.T) {
				entries, total := shape[0], shape[0]+shape[1]
				keys := make([]*crypto.Identity, total)
				ports := make([]uint16, total)
				users := make([]uint16, total)
				releases := make([]func(), total)
				nodes := make([]*Node, total)
				target := startTaggedTCPEcho(t, "verified-")
				addr := func(i int) string { return fmt.Sprintf("127.0.0.%d", 10+i) }
				multi := shape[0] == 1 && !reverse
				isDialer := func(i int) bool { return (i < entries) != reverse }
				for i := range keys {
					keys[i], _ = crypto.GenerateIdentity()
					reserve, release := labPorts(t)
					releases[i] = release
					if !isDialer(i) {
						ports[i] = reserve()
					}
					users[i] = reserve()
				}
				for _, dialer := range []bool{false, true} {
					for i := range keys {
						if isDialer(i) != dialer {
							continue
						}
						cfg := fmt.Sprintf(`schema_version = 2
[node]
id = "edge-%d"
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
`, i)
						if !dialer {
							cfg += fmt.Sprintf("[[transport_listen]]\ntransport = \"tcp\"\nport = %d\n", ports[i])
						}
						active := 1
						if multi {
							active = 2
						}
						members := ""
						for j := range keys {
							if (i < entries) == (j < entries) {
								continue
							}
							role := "entry"
							if j >= entries {
								role = "exit"
							}
							cfg += fmt.Sprintf("[[peers]]\nid = \"edge-%d\"\npublic_key = %q\n", j, config.FormatPublicKey(keys[j].PublicKey()))
							if dialer {
								sources := fmt.Sprintf("%q", addr(i))
								if multi {
									sources += `, "127.0.0.50"`
								}
								cfg += fmt.Sprintf("source_ips = [%s]\nipv4_pool = [%q]\n[[peers.endpoints]]\ntransport = \"tcp\"\nports = [%d]\n", sources, addr(j), ports[j])
							}
							members += fmt.Sprintf("[[tunnels.members]]\npeer_id = \"edge-%d\"\nrole = %q\n", j, role)
						}
						cfg += fmt.Sprintf(`[[tunnels]]
id = "matrix"
mode = "relay"
[tunnels.policy]
target_active_lanes = %d
max_total_lanes = 2
warm_standby_lanes = 0
%s
[[tunnels.services]]
id = "echo"
kind = "port"
port = %d
target_port = %d
protocols = ["tcp"]
`, active, members, users[i], target)
						releases[i]()
						nodes[i] = startTestNode(t, cfg, keys[i])
					}
				}
				for i := range entries {
					entry := nodes[i]
					waitPhase06(t, 8*time.Second, func() bool { return entry.Tunnels()[0].ReadyMembers == shape[1] })
					for j := entries; j < total; j++ {
						peer := core.NodeID(fmt.Sprintf("edge-%d", j))
						routes, _ := entry.routeSessionsScoped("matrix", []core.NodeID{peer}, core.ProtoTCP, core.ClassTunneled, "")
						if len(routes) != 1 || routes[0].sess.Peer() != peer || (routes[0].sess.Role() == session.Initiator) == reverse {
							t.Fatalf("wrong session for %d -> %d", i, j)
						}
						// Check real socket addresses, including both independent local
						// sources towards every exit in the 1x3 matrix.
						waitPhase06(t, 8*time.Second, func() bool {
							seen := map[string]bool{}
							for _, path := range routes[0].sess.Stats().Paths {
								if path.Draining || path.Suspect {
									continue
								}
								local, e1 := netip.ParseAddrPort(path.Meta.Local)
								remote, e2 := netip.ParseAddrPort(path.Meta.Remote)
								if e1 != nil || e2 != nil || remote.Addr().Unmap().String() != addr(j) {
									return false
								}
								seen[local.Addr().Unmap().String()] = true
							}
							return seen[addr(i)] && (!multi || seen["127.0.0.50"])
						})
						ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
						st, err := entry.Open(ctx, steering.Rule{TunnelID: "matrix", Peers: []core.NodeID{peer}, TargetPort: target}, frame.StreamHeader{Proto: core.ProtoTCP, Class: core.ClassTunneled, TargetPort: target, Client: parseAP("127.0.0.1:4567")})
						cancel()
						if err != nil {
							t.Fatal(err)
						}
						msg := fmt.Sprintf("%d-%d", i, j)
						_ = st.SetWriteDeadline(time.Now().Add(3 * time.Second))
						_ = st.SetReadDeadline(time.Now().Add(3 * time.Second))
						if _, err := io.WriteString(st, msg); err != nil {
							t.Fatal(err)
						}
						got := make([]byte, len("verified-")+len(msg))
						_, err = io.ReadFull(st, got)
						_ = st.Close()
						if err != nil || string(got) != "verified-"+msg {
							t.Fatalf("echo %q: %v", got, err)
						}
					}
				}
				if entries == 3 && shape[1] == 1 {
					// Keep the original application sockets open while a sibling dies.
					var clients []net.Conn
					probe := func(c net.Conn) {
						_ = c.SetDeadline(time.Now().Add(4 * time.Second))
						if _, err := io.WriteString(c, "alive"); err != nil {
							t.Fatal(err)
						}
						buf := make([]byte, len("verified-alive"))
						if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "verified-alive" {
							t.Fatalf("sibling stream %q: %v", buf, err)
						}
					}
					for i := range entries {
						c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", users[i]), 3*time.Second)
						if err != nil {
							t.Fatal(err)
						}
						defer c.Close()
						probe(c)
						clients = append(clients, c)
					}
					if err := nodes[0].Stop(); err != nil {
						t.Fatal(err)
					}
					for _, c := range clients[1:] {
						probe(c)
					}
					t.Log("two existing sockets survived loss of the third entry")
				}
			})
		}
	}
}
