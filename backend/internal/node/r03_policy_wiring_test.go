package node

import (
	"fmt"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

// TestR03MinReadyLanesAndMaxTotalLanesBehavioralWiring proves R03.1-R03.2:
//   - Setting min_ready_lanes=1 on a 1-lane tunnel reports State=ready;
//     raising min_ready_lanes=3 on the same 1-lane tunnel reports State=degraded.
//   - Setting max_total_lanes=1 locally strictly caps global session.standby_paths=3.
func TestR03MinReadyLanesAndMaxTotalLanesBehavioralWiring(t *testing.T) {
	backend := startTaggedTCPEcho(t, "R03:")
	entryID, _ := crypto.GenerateIdentity()
	exitID, _ := crypto.GenerateIdentity()
	interPort := freePort(t)
	userPort := freePort(t)

	exitTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "exit-r03"
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "entry-r03"
public_key = %q
[[tunnels]]
id = "tun-r03"
name = "R03 Wiring"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-r03"
  role = "entry"
  [[tunnels.services]]
  id = "s1"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, interPort, config.FormatPublicKey(entryID.PublicKey()), freePort(t), backend)

	makeEntry := func(minReady, targetActive, maxTotal int) string {
		return fmt.Sprintf(`
schema_version = 2
[node]
id = "entry-r03"
role = "hybrid"
identity_key_file = "unused"
[session]
version = 2
standby_paths = 3
[[peers]]
id = "exit-r03"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[tunnels]]
id = "tun-r03"
name = "R03 Wiring"
mode = "relay"
[tunnels.policy]
min_ready_lanes = %d
target_active_lanes = %d
warm_standby_lanes = 0
max_total_lanes = %d
allow_ambiguous_retry = true
  [[tunnels.members]]
  peer_id = "exit-r03"
  role = "exit"
  weight = 10
  [[tunnels.services]]
  id = "s1"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(exitID.PublicKey()), interPort, minReady, targetActive, maxTotal, userPort, backend)
	}

	nExit, err := New(parseNodeCfg(t, exitTOML), exitID, Options{})
	if err != nil {
		t.Fatalf("new exit: %v", err)
	}
	if err := nExit.Start(); err != nil {
		t.Fatalf("start exit: %v", err)
	}
	t.Cleanup(func() { _ = nExit.Stop() })

	// Start with min_ready_lanes=1, target=1, max_total_lanes=1 (must override global standby_paths=3!).
	nEntry, err := New(parseNodeCfg(t, makeEntry(1, 1, 1)), entryID, Options{})
	if err != nil {
		t.Fatalf("new entry: %v", err)
	}
	if err := nEntry.Start(); err != nil {
		t.Fatalf("start entry: %v", err)
	}
	t.Cleanup(func() { _ = nEntry.Stop() })

	waitPhase06(t, 5*time.Second, func() bool {
		tuns := nEntry.Tunnels()
		return len(tuns) == 1 && tuns[0].State == TunnelStateReady && tuns[0].ActiveLanes+tuns[0].StandbyLanes == 1
	})
	// Give standby dial loop a moment and assert max_total_lanes=1 prevented global standby_paths=3 from adding extra lanes!
	time.Sleep(150 * time.Millisecond)
	if tuns := nEntry.Tunnels(); tuns[0].ActiveLanes+tuns[0].StandbyLanes > 1 {
		t.Fatalf("global standby_paths=3 bypassed local max_total_lanes=1: active=%d standby=%d", tuns[0].ActiveLanes, tuns[0].StandbyLanes)
	}

	// Reload with min_ready_lanes=3, target=3, max_total=3 while only 1 endpoint/lane is available -> State MUST transition to degraded!
	if err := nEntry.Reload(parseNodeCfg(t, makeEntry(3, 3, 3))); err != nil {
		t.Fatalf("reload min_ready_lanes=3: %v", err)
	}
	waitPhase06(t, 5*time.Second, func() bool {
		tuns := nEntry.Tunnels()
		return len(tuns) == 1 && tuns[0].State == TunnelStateDegraded && tuns[0].ReadyMembers == 0 && !nEntry.ReadyForTraffic()
	})
}
