package node

import (
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
)

// wire is a TCP path that can go dead without telling either end.
type wire struct {
	l    net.Listener
	to   string
	mu   sync.Mutex
	down bool
	all  []net.Conn
}

func newWire(t *testing.T, to string) *wire {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	w := &wire{l: l, to: to}
	t.Cleanup(func() { _ = l.Close(); w.set(true) })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go w.carry(c)
		}
	}()
	return w
}

func (w *wire) carry(c net.Conn) {
	d, err := net.Dial("tcp", w.to)
	w.mu.Lock()
	if err != nil || w.down {
		w.mu.Unlock()
		_ = c.Close()
		if err == nil {
			_ = d.Close()
		}
		return
	}
	w.all = append(w.all, c, d)
	w.mu.Unlock()
	go func() { _, _ = io.Copy(c, d); _ = c.Close() }()
	_, _ = io.Copy(d, c)
	_ = d.Close()
}

func (w *wire) set(down bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.down = down
	if down {
		for _, c := range w.all {
			_ = c.Close()
		}
		w.all = nil
	}
}

// A peer that crashed comes back without the session. The link must open a
// new one at once, not when the resume timeout (30 s here) runs out.
func TestLinkRecoversFromPeerCrash(t *testing.T) {
	idA, _ := crypto.GenerateIdentity()
	idB, _ := crypto.GenerateIdentity()
	port := freePort(t)
	w := newWire(t, fmt.Sprintf("127.0.0.1:%d", port))
	server := fmt.Sprintf(`
[node]
id = "b"
role = "exit"
identity_key_file = "unused"
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "a"
public_key = %q
`, port, config.FormatPublicKey(idA.PublicKey()))
	b, err := New(parse(t, server), idB, Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	a := startTestNode(t, fmt.Sprintf(`
[node]
id = "a"
role = "relay"
identity_key_file = "unused"
[session]
resume_timeout = "30s"
[[peers]]
id = "b"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
`, config.FormatPublicKey(idB.PublicKey()), w.l.Addr().(*net.TCPAddr).Port), idA)
	waitPeersReady(t, a, []core.NodeID{"b"}, 10*time.Second)

	w.set(true) // nothing b says while stopping arrives
	if err := b.Stop(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	startTestNode(t, server, idB)
	w.set(false)
	start := time.Now()
	for {
		s := a.Snapshot()
		if len(s.Peers) == 1 && s.Peers[0].State == PeerUp && len(s.Peers[0].Sessions) == 1 && usable(s.Peers[0].Sessions[0]) {
			break
		}
		if time.Since(start) > 8*time.Second {
			t.Fatalf("not back after %v: %+v", time.Since(start), s.Peers)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Logf("back after %v", time.Since(start))
}

func usable(s SessionStatus) bool {
	for i := range s.Paths {
		if !s.Paths[i].Suspect && !s.Paths[i].Draining {
			return true
		}
	}
	return false
}
