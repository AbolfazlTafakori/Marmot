package node

import (
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

// routeGate is a loopback route that can be cut and restored. A connection
// that was open or made while the route was cut never carries another byte,
// as one stuck in TCP's retransmission backoff; connections made after the
// restore work at once.
type routeGate struct {
	l    net.Listener
	to   string
	cut  atomic.Bool
	lost atomic.Int64 // connections made while cut

	mu    sync.Mutex
	conns []net.Conn
	dead  []*atomic.Bool
}

func newRouteGate(t *testing.T, to string) *routeGate {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := &routeGate{l: l, to: to}
	t.Cleanup(func() {
		_ = l.Close()
		g.mu.Lock()
		defer g.mu.Unlock()
		for _, c := range g.conns {
			_ = c.Close()
		}
	})
	go g.accept()
	return g
}

func (g *routeGate) port() int { return g.l.Addr().(*net.TCPAddr).Port }

func (g *routeGate) accept() {
	for {
		c, err := g.l.Accept()
		if err != nil {
			return
		}
		dead := &atomic.Bool{}
		g.mu.Lock()
		g.conns = append(g.conns, c)
		if g.cut.Load() {
			dead.Store(true)
			g.lost.Add(1)
			g.mu.Unlock()
			continue // held, never forwarded
		}
		d, err := net.Dial("tcp", g.to)
		if err != nil {
			g.mu.Unlock()
			_ = c.Close()
			continue
		}
		g.conns, g.dead = append(g.conns, d), append(g.dead, dead)
		g.mu.Unlock()
		go forwardUnlessDead(d, c, dead)
		go forwardUnlessDead(c, d, dead)
	}
}

func forwardUnlessDead(dst, src net.Conn, dead *atomic.Bool) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if dead.Load() {
			return // keep both ends open and silent
		}
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			_ = dst.Close()
			return
		}
	}
}

func (g *routeGate) blackhole() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cut.Store(true)
	for _, d := range g.dead {
		d.Store(true)
	}
}

func (g *routeGate) restore() { g.cut.Store(false) }

// The two moments at which the chaos phase 1 stall was seen: the route of the
// standby comes back, and the active one is cut, while the standby's re-dial
// is either still in flight or about to give up. In the second case the next
// dial the maintainer makes goes to the route that was just cut.
func TestStandbyRedialGivesWayToFailover(t *testing.T) {
	for _, tc := range []struct {
		name       string
		version    int
		intoRedial time.Duration // how long the re-dial has hung at the swap
	}{
		{"in flight", 1, 0},
		{"about to time out", 1, dialTimeout - time.Second},
		{"in flight, session v2", 2, 0},
		{"about to time out, session v2", 2, dialTimeout - time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) { standbyRedialStall(t, tc.version, tc.intoRedial) })
	}
}

func standbyRedialStall(t *testing.T, version int, intoRedial time.Duration) {
	t.Helper()
	entryID, _ := crypto.GenerateIdentity()
	exitID, _ := crypto.GenerateIdentity()
	listenA, listenB, user := freeLabPort(t), freeLabPort(t), freeLabPort(t)
	echo := echoServer(t)
	startTestNode(t, fmt.Sprintf(`
[node]
id = "kharej-01"
identity_key_file = "unused"
[session]
version = %d
[[transport_listen]]
transport = "tls"
port = %d
[[transport_listen]]
transport = "tls"
port = %d
[[peers]]
id = "iran-01"
public_key = %q
`, version, listenA, listenB, config.FormatPublicKey(entryID.PublicKey())), exitID)
	gates := []*routeGate{
		newRouteGate(t, fmt.Sprintf("127.0.0.1:%d", listenA)),
		newRouteGate(t, fmt.Sprintf("127.0.0.1:%d", listenB)),
	}
	entry := startTestNode(t, fmt.Sprintf(`
[node]
id = "iran-01"
identity_key_file = "unused"
[steering]
tunneled_ports = [%d]
[steering.port_map]
%d = %d
[session]
probe_interval = "250ms"
standby_paths = 1
[[peers]]
id = "kharej-01"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tls"
  ports = [%d, %d]
  options = { sni = "www.example.com" }
`, user, user, echo, config.FormatPublicKey(exitID.PublicKey()), gates[0].port(), gates[1].port()), entryID)

	// paths returns the gates that carry the active and the standby path.
	paths := func() (active, standby *routeGate, n int) {
		for _, p := range entry.Snapshot().Peers {
			for _, s := range p.Sessions {
				for _, path := range s.Paths {
					n++
					for _, g := range gates {
						if path.Meta.Remote != g.l.Addr().String() {
							continue
						}
						if path.Active {
							active = g
						} else {
							standby = g
						}
					}
				}
			}
		}
		return active, standby, n
	}
	eventually := func(what string, within time.Duration, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(within)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	eventually("two paths never came up", 10*time.Second, func() bool {
		active, standby, n := paths()
		return n == 2 && active != nil && standby != nil && active != standby
	})
	active, standby, _ := paths()

	c, err := userRoundTrip(t, user, "before")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	standby.blackhole()
	eventually("the standby re-dial never reached the cut route", 10*time.Second, func() bool {
		return standby.lost.Load() > 0
	})
	time.Sleep(intoRedial)
	standby.restore()
	cutAt := time.Now()
	active.blackhole()

	_ = c.SetDeadline(cutAt.Add(30 * time.Second))
	got := make([]byte, 5)
	if _, err := c.Write([]byte("after")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(c, got); err != nil || string(got) != "after" {
		t.Fatalf("stream after the cut: %q %v", got, err)
	}
	// The watchdog notices the cut after DeadAfter; the rest is the failover.
	stall, limit := time.Since(cutAt), minDeadAfter+1500*time.Millisecond
	t.Logf("stalled %v", stall.Round(time.Millisecond))
	if stall > limit {
		t.Errorf("stream stalled %v after the active path was cut, limit %v", stall.Round(time.Millisecond), limit)
	}
}
