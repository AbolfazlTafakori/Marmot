package node

import (
	"fmt"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

// TestPhase08MixedFramerTunnelsAndMultiTransportLanes verifies Section 5.4:
//   - One entry node running concurrent tunnels with different compatible
//     framers/transports: tun-tcp (TCP stream framer) and tun-udp (UDP datagram framer).
//   - A third tunnel (tun-mix) carrying heterogeneous multi-transport lanes
//     (TCP + UDP simultaneously on one v2 session) with exact payload delivery.
func TestPhase08MixedFramerTunnelsAndMultiTransportLanes(t *testing.T) {
	backendTCP := startTaggedTCPEcho(t, "TCP:")
	backendUDP := startTaggedTCPEcho(t, "UDP:")
	backendMix := startTaggedTCPEcho(t, "MIX:")

	entryID, _ := crypto.GenerateIdentity()
	entryPub := config.FormatPublicKey(entryID.PublicKey())

	exitTCPID, _ := crypto.GenerateIdentity()
	exitUDPID, _ := crypto.GenerateIdentity()
	exitMixID, _ := crypto.GenerateIdentity()

	tcpPort, releaseTCP := labPorts(t)
	udpPort, releaseUDP := labPorts(t)
	mixPort, releaseMix := labPorts(t)
	userPort, releaseUsers := labPorts(t)
	tcpListen, udpListen := tcpPort(), udpPort()
	mixTCPListen, mixUDPListen := mixPort(), mixPort()
	userTCP, userUDP, userMix := userPort(), userPort(), userPort()

	startExit := func(release func(), id string, ident *crypto.Identity, tunID string, listens string, targetPort uint16) {
		toml := fmt.Sprintf(`
schema_version = 2
[node]
id = %q
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
%s
[[peers]]
id = "entry-p08"
public_key = %q
[[tunnels]]
id = %q
name = %q
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-p08"
  role = "entry"
  [[tunnels.services]]
  id = "svc"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, id, listens, entryPub, tunID, tunID, freePort(t), targetPort)
		n, err := New(parseNodeCfg(t, toml), ident, Options{})
		if err != nil {
			t.Fatalf("new %s: %v", id, err)
		}
		release()
		if err := n.Start(); err != nil {
			t.Fatalf("start %s: %v", id, err)
		}
		t.Cleanup(func() { _ = n.Stop() })
	}

	startExit(releaseTCP, "exit-p08-tcp", exitTCPID, "tun-tcp",
		fmt.Sprintf("[[transport_listen]]\ntransport = \"tcp\"\nport = %d\n", tcpListen), backendTCP)
	startExit(releaseUDP, "exit-p08-udp", exitUDPID, "tun-udp",
		fmt.Sprintf("[[transport_listen]]\ntransport = \"udp\"\nport = %d\n", udpListen), backendUDP)
	startExit(releaseMix, "exit-p08-mix", exitMixID, "tun-mix",
		fmt.Sprintf("[[transport_listen]]\ntransport = \"tcp\"\nport = %d\n[[transport_listen]]\ntransport = \"udp\"\nport = %d\n", mixTCPListen, mixUDPListen), backendMix)

	entryTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "entry-p08"
role = "hybrid"
identity_key_file = "unused"
[session]
version = 2
probe_interval = "200ms"
[[peers]]
id = "exit-p08-tcp"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[peers]]
id = "exit-p08-udp"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "udp"
  ports = [%d]
[[peers]]
id = "exit-p08-mix"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
  [[peers.endpoints]]
  transport = "udp"
  ports = [%d]
[[tunnels]]
id = "tun-tcp"
name = "TCP Stream Framer"
mode = "relay"
  [[tunnels.members]]
  peer_id = "exit-p08-tcp"
  role = "exit"
  [[tunnels.services]]
  id = "svc-tcp"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-udp"
name = "UDP Datagram Framer"
mode = "relay"
  [[tunnels.members]]
  peer_id = "exit-p08-udp"
  role = "exit"
  [[tunnels.services]]
  id = "svc-udp"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-mix"
name = "Mixed TCP+UDP Lanes"
mode = "relay"
[tunnels.policy]
target_active_lanes = 2
  [[tunnels.members]]
  peer_id = "exit-p08-mix"
  role = "exit"
  [[tunnels.services]]
  id = "svc-mix"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(exitTCPID.PublicKey()), tcpListen,
		config.FormatPublicKey(exitUDPID.PublicKey()), udpListen,
		config.FormatPublicKey(exitMixID.PublicKey()), mixTCPListen, mixUDPListen,
		userTCP, backendTCP,
		userUDP, backendUDP,
		userMix, backendMix)

	nEntry, err := New(parseNodeCfg(t, entryTOML), entryID, Options{})
	if err != nil {
		t.Fatalf("new entry: %v", err)
	}
	releaseUsers()
	if err := nEntry.Start(); err != nil {
		t.Fatalf("start entry: %v", err)
	}
	t.Cleanup(func() { _ = nEntry.Stop() })

	// All 3 tunnels (TCP stream framer, UDP datagram framer, and mixed TCP+UDP lanes) deliver exact payloads.
	waitPhase06(t, 6*time.Second, func() bool {
		r1, e1 := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", userTCP), "one")
		r2, e2 := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", userUDP), "two")
		r3, e3 := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", userMix), "three")
		return e1 == nil && r1 == "TCP:one" &&
			e2 == nil && r2 == "UDP:two" &&
			e3 == nil && r3 == "MIX:three"
	})

	// Verify tun-mix actually established BOTH TCP and UDP transport lanes concurrently.
	waitPhase06(t, 5*time.Second, func() bool {
		st := nEntry.Snapshot()
		seenTCP, seenUDP := false, false
		for _, p := range st.Peers {
			if p.ID != "exit-p08-mix" {
				continue
			}
			for _, sess := range p.Sessions {
				for _, path := range sess.Paths {
					if path.Meta.Transport == "tcp" {
						seenTCP = true
					}
					if path.Meta.Transport == "udp" {
						seenUDP = true
					}
				}
			}
		}
		return seenTCP && seenUDP
	})
}
