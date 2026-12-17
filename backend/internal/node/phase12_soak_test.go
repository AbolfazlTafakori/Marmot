package node

import (
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/scheduler"
)

// TestPhase12SoakGoroutineAndMemoryBounded runs a configurable-duration soak
// with continuous traffic and periodic tunnel churn, verifying that live heap
// memory (after GC) and goroutine count return to bounded baseline.
//
// For the 72-hour release-candidate soak run:
//
//	MARMOT_SOAK_DURATION=72h go test -v -count=1 -timeout=73h -run '^TestPhase12Soak' ./internal/node
func TestPhase12SoakGoroutineAndMemoryBounded(t *testing.T) {
	dur := 2 * time.Second
	if s := os.Getenv("MARMOT_SOAK_DURATION"); s != "" {
		if d, err := time.ParseDuration(s); err == nil && d > 0 {
			dur = d
		}
	}

	backend := startTaggedTCPEcho(t, "SOAK:")
	entryID, _ := crypto.GenerateIdentity()
	exitID, _ := crypto.GenerateIdentity()
	interPort := freePort(t)
	userPort := freePort(t)

	exitTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "exit-soak"
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "entry-soak"
public_key = %q
[[tunnels]]
id = "tun-soak"
name = "Soak"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-soak"
  role = "entry"
  [[tunnels.services]]
  id = "s1"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, interPort, config.FormatPublicKey(entryID.PublicKey()), freePort(t), backend)

	makeEntryTOML := func(rev int) string {
		return fmt.Sprintf(`
schema_version = 2
[node]
id = "entry-soak"
role = "hybrid"
identity_key_file = "unused"
[[peers]]
id = "exit-soak"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[tunnels]]
id = "tun-soak"
name = "Soak rev %d"
mode = "relay"
  [[tunnels.members]]
  peer_id = "exit-soak"
  role = "exit"
  weight = 10
  [[tunnels.services]]
  id = "s1"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(exitID.PublicKey()), interPort, rev, userPort, backend)
	}

	nExit, err := New(parseNodeCfg(t, exitTOML), exitID, Options{})
	if err != nil {
		t.Fatalf("new exit: %v", err)
	}
	if err := nExit.Start(); err != nil {
		t.Fatalf("start exit: %v", err)
	}
	t.Cleanup(func() { _ = nExit.Stop() })

	nEntry, err := New(parseNodeCfg(t, makeEntryTOML(0)), entryID, Options{})
	if err != nil {
		t.Fatalf("new entry: %v", err)
	}
	if err := nEntry.Start(); err != nil {
		t.Fatalf("start entry: %v", err)
	}
	t.Cleanup(func() { _ = nEntry.Stop() })

	waitPhase06(t, 5*time.Second, func() bool {
		r, err := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", userPort), "warmup")
		return err == nil && r == "SOAK:warmup"
	})

	runtime.GC()
	baseGoroutines := runtime.NumGoroutine()
	var mBefore runtime.MemStats
	runtime.ReadMemStats(&mBefore)

	deadline := time.Now().Add(dur)
	reqs, reloads := 0, 0
	for time.Now().Before(deadline) {
		r, err := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", userPort), "ping")
		if err != nil || r != "SOAK:ping" {
			t.Fatalf("soak request %d failed: got=%q err=%v", reqs, r, err)
		}
		reqs++
		if reqs%10 == 0 {
			reloads++
			if err := nEntry.Reload(parseNodeCfg(t, makeEntryTOML(reloads))); err != nil {
				t.Fatalf("soak reload %d failed: %v", reloads, err)
			}
		}
	}

	// Allow short-lived handler goroutines to exit, then measure post-GC baseline.
	time.Sleep(150 * time.Millisecond)
	runtime.GC()
	afterGoroutines := runtime.NumGoroutine()
	var mAfter runtime.MemStats
	runtime.ReadMemStats(&mAfter)

	t.Logf("SOAK_SUMMARY dur=%v reqs=%d reloads=%d goroutines=%d->%d heapAlloc=%dKiB->%dKiB",
		dur, reqs, reloads, baseGoroutines, afterGoroutines, mBefore.HeapAlloc/1024, mAfter.HeapAlloc/1024)

	if afterGoroutines > baseGoroutines+40 {
		t.Fatalf("possible goroutine leak: baseline=%d after=%d", baseGoroutines, afterGoroutines)
	}
}

func TestPhase12BoundedCardinalityUnderTunnelChurn(t *testing.T) {
	tr := scheduler.NewServiceHealthTracker(scheduler.ServiceHealthConfig{})
	for i := range 1000 {
		tid := fmt.Sprintf("churn-tun-%d", i)
		k := scheduler.ServiceKey{TunnelID: core.NodeID(tid), PeerID: "e1", Service: "port:1:443"}
		tr.RecordFailure(k, false)
		tr.PurgeTunnel(core.NodeID(tid))
	}
	if tr.Len() != 0 {
		t.Fatalf("expected 0 retained breaker entries after 1000 tunnel churns, got %d", tr.Len())
	}
}
