package node

import (
	"fmt"
	"testing"
	"time"

	"marmot/internal/core"
)

func TestSpeedTestBetweenNodes(t *testing.T) {
	p := freePort(t)
	f, _ := twoNodes(t, "", fmt.Sprintf("  [[peers.endpoints]]\n  transport = \"tcp\"\n  ports = [%d]", p), "",
		fmt.Sprintf("[[transport_listen]]\ntransport = \"tcp\"\nport = %d", p))
	waitUntil(t, func() bool { return len(onlySession(t, f.iran).Paths) > 0 })
	peer := f.iran.Snapshot().Peers[0].ID
	res, err := f.iran.SpeedTest(t.Context(), peer, time.Second, 2)
	if err != nil {
		t.Fatal(err)
	}
	if res.DownBps < 10_000_000 || res.UpBps < 10_000_000 || res.IdlePingMs <= 0 || res.LoadPingMs <= 0 || res.Streams != 2 {
		t.Fatalf("%+v", res)
	}
	t.Logf("%+v", res)
	if _, err := f.iran.SpeedTest(t.Context(), core.NodeID("nobody"), time.Second, 1); err == nil {
		t.Fatal("tested an unknown peer")
	}
}
