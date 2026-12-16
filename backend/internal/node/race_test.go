package node

import (
	"fmt"
	"net"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

// TestSingleSlowRouteStopDoesNotDeadlock reproduces the Windows API test hang:
// when a peer has a single slow/stalled route whose handshake exceeds
// raceStagger (1 s), establish must not launch duplicate dials under the same
// candidate key or block on resCh during Stop.
func TestSingleSlowRouteStopDoesNotDeadlock(t *testing.T) {
	blackhole, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blackhole.Close() }()

	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			c, err := blackhole.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				<-done
				_ = conn.Close()
			}(c)
		}
	}()

	localID, _ := crypto.GenerateIdentity()
	remoteID, _ := crypto.GenerateIdentity()
	port := blackhole.Addr().(*net.TCPAddr).Port

	toml := fmt.Sprintf(`[node]
id = "n-local"
identity_key_file = "unused.key"
[local]
ipv4_pool = ["127.0.0.1"]
[[peers]]
id = "n-remote"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[api]
listen = "127.0.0.1:%d"
`, config.FormatPublicKey(remoteID.PublicKey()), port, freePort(t))

	loaded, err := config.Parse([]byte(toml))
	if err != nil {
		t.Fatal(err)
	}
	n, err := New(loaded.Config, localID, Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}

	// Wait past two raceStagger intervals (2.2 s) while the single TCP route stalls.
	time.Sleep(2200 * time.Millisecond)

	stopped := make(chan error, 1)
	go func() { stopped <- n.Stop() }()

	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("Stop returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Node.Stop deadlocked while canceling stalled single-route dial race")
	}
}
