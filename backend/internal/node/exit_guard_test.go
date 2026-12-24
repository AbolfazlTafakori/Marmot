package node

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/session"
	"marmot/internal/steering"
)

// blackhole is a TCP path that can swallow everything while its
// connections stay open, as a filtered route or a powered-off host does.
type blackhole struct {
	l     net.Listener
	to    string
	mu    sync.Mutex
	cond  *sync.Cond
	dead  bool
	conns []net.Conn
}

func newBlackhole(t *testing.T, to string) *blackhole {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &blackhole{l: l, to: to}
	b.cond = sync.NewCond(&b.mu)
	t.Cleanup(func() {
		_ = l.Close()
		b.heal()
	})
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				b.wait()
				d, err := net.Dial("tcp", b.to)
				if err != nil {
					_ = c.Close()
					return
				}
				b.mu.Lock()
				b.conns = append(b.conns, c, d)
				b.mu.Unlock()
				go b.copy(c, d)
				b.copy(d, c)
			}()
		}
	}()
	return b
}

func (b *blackhole) wait() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for b.dead {
		b.cond.Wait()
	}
}

func (b *blackhole) copy(dst, src net.Conn) {
	defer func() { _ = dst.Close(); _ = src.Close() }()
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		b.wait()
		if n > 0 {
			if _, err := dst.Write(buf[:n]); err != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (b *blackhole) cut() { b.mu.Lock(); b.dead = true; b.mu.Unlock() }

// heal lets new connections through; the old ones died meanwhile.
func (b *blackhole) heal() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.dead = false
	for _, c := range b.conns {
		_ = c.Close()
	}
	b.conns = nil
	b.cond.Broadcast()
}

// tagServer answers every connection with its name and then echoes.
func tagServer(t *testing.T, addr, name string) uint16 {
	l, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				_, _ = c.Write([]byte(name))
				_, _ = io.Copy(c, c)
			}()
		}
	}()
	return uint16(l.Addr().(*net.TCPAddr).Port)
}

// TestExitGuardBlackhole cuts the primary exit without a reset. New streams
// must move at once, stuck ones must be released after failover_after, and
// the primary must prove itself before it leads again.
func TestExitGuardBlackhole(t *testing.T) {
	target := tagServer(t, "127.0.0.1:0", "S2")
	tagServer(t, fmt.Sprintf("127.0.0.2:%d", target), "S1")
	entryID, _ := crypto.GenerateIdentity()
	ids := map[string]*crypto.Identity{}
	ports := map[string]int{}
	for name, host := range map[string]string{"exit-1": "127.0.0.2", "exit-2": "127.0.0.1"} {
		id, _ := crypto.GenerateIdentity()
		listen := freeLabPort(t)
		startTestNode(t, fmt.Sprintf(`
schema_version = 2
[node]
id = %q
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
target_host = %q
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "entry"
public_key = %q
[[tunnels]]
id = "tun"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry"
  role = "entry"
  [[tunnels.services]]
  id = "svc"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, name, host, listen, config.FormatPublicKey(entryID.PublicKey()), freeLabPort(t), target), id)
		ids[name], ports[name] = id, int(listen)
	}
	path := newBlackhole(t, fmt.Sprintf("127.0.0.1:%d", ports["exit-1"]))
	const after, back = 2 * time.Second, 3 * time.Second
	entry := startTestNode(t, fmt.Sprintf(`
schema_version = 2
[node]
id = "entry"
role = "hybrid"
identity_key_file = "unused"
[session]
version = 2
probe_interval = "200ms"
[[peers]]
id = "exit-1"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[peers]]
id = "exit-2"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[tunnels]]
id = "tun"
mode = "relay"
  [tunnels.policy]
  routing = "standby"
  failover_after = %q
  failback_after = %q
  [[tunnels.members]]
  peer_id = "exit-1"
  role = "exit"
  priority = 1
  [[tunnels.members]]
  peer_id = "exit-2"
  role = "exit"
  priority = 2
  [[tunnels.services]]
  id = "svc"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(ids["exit-1"].PublicKey()), path.l.Addr().(*net.TCPAddr).Port,
		config.FormatPublicKey(ids["exit-2"].PublicKey()), ports["exit-2"], after, back, freeLabPort(t), target), entryID)
	ready := func(n int) func() bool {
		return func() bool { ts := entry.Tunnels(); return len(ts) == 1 && ts[0].ReadyMembers == n }
	}
	waitPhase06(t, 10*time.Second, ready(2))

	open := func() (session.Stream, string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		st, err := entry.Open(ctx, steering.Rule{TunnelID: "tun", Peers: []core.NodeID{"exit-1", "exit-2"}, TargetPort: target},
			frame.StreamHeader{Proto: core.ProtoTCP, Class: core.ClassTunneled, TargetPort: target, Client: parseAP("127.0.0.1:4444")})
		if err != nil {
			return nil, "", err
		}
		name := make([]byte, 2)
		if _, err := io.ReadFull(st, name); err != nil {
			_ = st.Close()
			return nil, "", err
		}
		return st, string(name), nil
	}
	stuck, name, err := open()
	if err != nil || name != "S1" {
		t.Fatalf("before the cut: %q %v", name, err)
	}

	time.Sleep(2 * guardTick) // let the guard see it healthy
	path.cut()
	cut := time.Now()
	released := make(chan time.Duration, 1)
	go func() {
		_, _ = io.Copy(io.Discard, stuck)
		released <- time.Since(cut)
	}()
	for {
		st, name, err := open()
		if err == nil {
			_ = st.Close()
			if name == "S2" {
				break
			}
		}
		if time.Since(cut) > 3*time.Second {
			t.Fatalf("new streams did not move: %q %v", name, err)
		}
	}
	t.Logf("new streams moved after %v", time.Since(cut).Round(time.Millisecond))
	select {
	case d := <-released:
		t.Logf("stuck stream released after %v", d.Round(time.Millisecond))
		if d < after/2 || d > after+2*time.Second {
			t.Fatalf("released after %v, want about %v", d, after)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("stuck stream was never released")
	}

	path.heal()
	waitPhase06(t, 15*time.Second, ready(2))
	healed := time.Now()
	for {
		st, name, err := open()
		if err != nil {
			t.Fatalf("after the primary returned: %v", err)
		}
		_ = st.Close()
		if name == "S1" {
			break
		}
		if time.Since(healed) > 10*back {
			t.Fatal("the primary never led again")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if d := time.Since(healed); d < back/2 {
		t.Fatalf("the primary led again after only %v", d)
	} else {
		t.Logf("primary leads again after %v", d.Round(time.Millisecond))
	}
}

func TestExitGuardHoldGrowsAndForgets(t *testing.T) {
	var g exitGuard
	now := time.Now()
	hold := 10 * time.Second
	for _, want := range []time.Duration{10, 20, 40, 80, 160, 300, 300} {
		g.fail(now, hold)
		if got := g.until.Sub(now); got != want*time.Second {
			t.Fatalf("hold %v, want %v", got, want*time.Second)
		}
	}
	now = now.Add(strikeMemory + time.Second)
	g.fail(now, hold)
	if got := g.until.Sub(now); got != hold {
		t.Fatalf("old failures still count: %v", got)
	}
}

// An exit whose quality swings is as bad for users as one that stays bad.
func TestExitGuardAddsUpBadMoments(t *testing.T) {
	n := &Node{guards: map[memberKey]*exitGuard{}, log: slog.New(slog.DiscardHandler), events: newEventBus()}
	tun := &guardedTunnel{id: "t"}
	tun.policy.FailbackAfter, tun.policy.FailoverLoss = config.Duration(10*time.Second), 20
	best := &exitView{peer: "b", ready: true, rtt: 80 * time.Millisecond}
	now, key := time.Now(), memberKey{"t", "a"}
	run := func(ticks int, slow func(i int) bool) {
		for i := range ticks {
			v := &exitView{peer: "a", ready: true, rtt: 90 * time.Millisecond}
			if slow(i) {
				v.rtt = 900 * time.Millisecond
			}
			now = now.Add(guardTick)
			n.judgeExit(tun, v, best, now)
		}
	}
	run(200, func(i int) bool { return i%4 == 0 })
	if g := n.guards[key]; !g.until.IsZero() {
		t.Fatal("a slow moment now and then demoted the exit")
	}
	run(80, func(i int) bool { return i%3 != 0 })
	if g := n.guards[key]; !g.until.After(now) {
		t.Fatal("an exit that is slow two thirds of the time still leads")
	}
}
