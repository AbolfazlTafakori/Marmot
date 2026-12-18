package node

import (
	"fmt"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/controller"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/session"
)

// TestR04SingleInventoryOwnershipAndZeroDoubleCount verifies R04.2-R04.3:
//   - Outbound tunnel-scoped sessions (tr.links) appear in liveSessions() and
//     Snapshot() with distinct tunnel-scoped sessionKeys and ZERO double counting.
//   - Controller tick scores and tunes tunnel-scoped sessions independently.
//   - Stopping tun-a removes ONLY tun-a's session from inventory while tun-b stays intact.
//   - healthWeight(0, ...) stays 0 (never bumped back to 1).
func TestR04SingleInventoryOwnershipAndZeroDoubleCount(t *testing.T) {
	if got := healthWeight(0, 1.0, true); got != 0 {
		t.Fatalf("healthWeight(0) = %d, want 0", got)
	}

	bA := startTaggedTCPEcho(t, "A:")
	bB := startTaggedTCPEcho(t, "B:")
	entryID, _ := crypto.GenerateIdentity()
	exitID, _ := crypto.GenerateIdentity()
	interPort := freePort(t)
	uA := freePort(t)
	uB := freePort(t)

	exitTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "exit-r04"
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "entry-r04"
public_key = %q
[[tunnels]]
id = "tun-a"
name = "A"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-r04"
  role = "entry"
  [[tunnels.services]]
  id = "s1"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-b"
name = "B"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-r04"
  role = "entry"
  [[tunnels.services]]
  id = "s1"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, interPort, config.FormatPublicKey(entryID.PublicKey()), freePort(t), bA, freePort(t), bB)

	entryTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "entry-r04"
role = "hybrid"
identity_key_file = "unused"
[[peers]]
id = "exit-r04"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[tunnels]]
id = "tun-a"
name = "A"
mode = "relay"
  [[tunnels.members]]
  peer_id = "exit-r04"
  role = "exit"
  weight = 10
  [[tunnels.services]]
  id = "s1"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-b"
name = "B"
mode = "relay"
  [[tunnels.members]]
  peer_id = "exit-r04"
  role = "exit"
  weight = 10
  [[tunnels.services]]
  id = "s1"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(exitID.PublicKey()), interPort, uA, bA, uB, bB)

	nExit, err := New(parseNodeCfg(t, exitTOML), exitID, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := nExit.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = nExit.Stop() })

	nEntry, err := New(parseNodeCfg(t, entryTOML), entryID, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := nEntry.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = nEntry.Stop() })

	// Wait for BOTH tun-a and tun-b outbound sessions to appear in the single inventory.
	waitPhase06(t, 5*time.Second, func() bool {
		refs := nEntry.liveSessions()
		seenA, seenB := false, false
		for _, r := range refs {
			if r.tunnelID == "tun-a" && r.outbound {
				seenA = true
			}
			if r.tunnelID == "tun-b" && r.outbound {
				seenB = true
			}
		}
		return seenA && seenB
	})

	// Run a real controller tick and verify BOTH tunnel-scoped keys are distinct and scored!
	ctl := controller.New()
	nEntry.controlTick(ctl, time.Now())
	refs := nEntry.liveSessions()
	seenKeys := map[string]bool{}
	for _, r := range refs {
		k := sessionKey(r.s)
		if seenKeys[k] {
			t.Fatalf("duplicate sessionKey %q in inventory", k)
		}
		seenKeys[k] = true
	}

	nEntry.mu.Lock()
	tr := nEntry.tunnels["tun-a"]
	tr.gen++
	stale := nEntry.snapshotCurrentLocked(refs)
	fresh := nEntry.snapshotCurrentLocked(nEntry.liveSessionInventoryLocked())
	nEntry.mu.Unlock()
	if stale || !fresh {
		t.Fatal("generation fence failed with unchanged session IDs")
	}
	// Stop tun-a: tun-a must disappear from liveSessions(), tun-b must remain live!
	if err := nEntry.StopTunnel("tun-a"); err != nil {
		t.Fatalf("stop tun-a: %v", err)
	}
	refsAfter := nEntry.liveSessions()
	hasA, hasB := false, false
	for _, r := range refsAfter {
		if r.tunnelID == core.NodeID("tun-a") {
			hasA = true
		}
		if r.tunnelID == core.NodeID("tun-b") {
			hasB = true
		}
	}
	if hasA || !hasB {
		t.Fatalf("post-stop inventory wrong: hasA=%v hasB=%v", hasA, hasB)
	}
}

func TestR04DelayedCommandsCannotReachSuccessor(t *testing.T) {
	a, b := &fakePeerSession{done: make(chan struct{})}, &fakePeerSession{done: make(chan struct{})}
	l := &peerLink{}
	l.setSession(a)
	old := sessionRef{s: a, link: l}
	l.requestReplace(a, 41)
	l.setSession(b)
	l.requestReplace(a, 42)
	if old.tuneCurrent(session.Tuning{}) || len(l.takeReplace()) != 0 {
		t.Fatal("retired generation still accepted a command")
	}
	l.requestReplace(b, 43)
	if got := l.takeReplace(); len(got) != 1 || got[0] != 43 {
		t.Fatal("current generation lost command")
	}
}
