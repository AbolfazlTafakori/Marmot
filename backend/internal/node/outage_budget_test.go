package node

import (
	"fmt"
	"io"
	"net"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

type cutGate struct {
	l    net.Listener
	dead atomic.Pointer[atomic.Bool]
}

// cuttableGate forwards to addr; cut kills open connections silently while new
// ones work. With addr empty it accepts and never answers.
func cuttableGate(t *testing.T, to string) *cutGate {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := &cutGate{l: l}
	g.dead.Store(&atomic.Bool{})
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = c.Close() })
			if to == "" {
				continue
			}
			d, err := net.Dial("tcp", to)
			if err != nil {
				_ = c.Close()
				continue
			}
			t.Cleanup(func() { _ = d.Close() })
			dead := g.dead.Load()
			cp := func(dst, src net.Conn) {
				buf := make([]byte, 32<<10)
				for {
					n, err := src.Read(buf)
					if dead.Load() {
						return
					}
					if n > 0 {
						_, _ = dst.Write(buf[:n])
					}
					if err != nil {
						_ = dst.Close()
						return
					}
				}
			}
			go cp(c, d)
			go cp(d, c)
		}
	}()
	return g
}
func (g *cutGate) port() int { return g.l.Addr().(*net.TCPAddr).Port }
func (g *cutGate) cut()      { g.dead.Swap(&atomic.Bool{}).Store(true) }

func TestOutageDoesNotQueueBehindDeadPeers(t *testing.T) {
	old := runtime.GOMAXPROCS(1) // 8 reconnect slots, as on a small server
	defer runtime.GOMAXPROCS(old)
	for _, deadPeers := range []int{0, 24} {
		t.Run(fmt.Sprint(deadPeers), func(t *testing.T) { outageStall(t, deadPeers) })
	}
}

func outageStall(t *testing.T, deadPeers int) {
	entryID, _ := crypto.GenerateIdentity()
	exitID, _ := crypto.GenerateIdentity()
	listen, user := freeLabPort(t), freeLabPort(t)
	echo := echoServer(t)
	startTestNode(t, fmt.Sprintf(`
[node]
id = "kharej-01"
identity_key_file = "unused"
[session]
version = 2
[[transport_listen]]
transport = "tls"
port = %d
[[peers]]
id = "iran-01"
public_key = %q
`, listen, config.FormatPublicKey(entryID.PublicKey())), exitID)
	gate, hole := cuttableGate(t, fmt.Sprintf("127.0.0.1:%d", listen)), cuttableGate(t, "")
	var b strings.Builder
	fmt.Fprintf(&b, `
[node]
id = "iran-01"
identity_key_file = "unused"
[steering]
tunneled_ports = [%d]
[steering.port_map]
%d = %d
[session]
probe_interval = "250ms"
standby_paths = 0
[[peers]]
id = "kharej-01"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tls"
  ports = [%d]
  options = { sni = "www.example.com" }
`, user, user, echo, config.FormatPublicKey(exitID.PublicKey()), gate.port())
	for i := range deadPeers {
		id, _ := crypto.GenerateIdentity()
		fmt.Fprintf(&b, `
[[peers]]
id = "dead-%02d"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tls"
  ports = [%d]
  options = { sni = "www.example.com" }
`, i, config.FormatPublicKey(id.PublicKey()), hole.port())
	}
	startTestNode(t, b.String(), entryID)
	var c net.Conn
	for end := time.Now().Add(80 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		var err error
		if c, err = userRoundTrip(t, user, "before"); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal(err)
		}
	}
	defer func() { _ = c.Close() }()
	time.Sleep(2 * time.Second)
	gate.cut()
	at := time.Now()
	_ = c.SetDeadline(at.Add(60 * time.Second))
	_, _ = c.Write([]byte("after"))
	got := make([]byte, 5)
	_, err := io.ReadFull(c, got)
	// 3 s is detection; waiting for a dead peer's slot took 20 s and more.
	if stall := time.Since(at); err != nil || string(got) != "after" || stall > 10*time.Second {
		t.Fatalf("with %d dead peers the stream resumed after %v: %q %v", deadPeers, stall, got, err)
	}
}
