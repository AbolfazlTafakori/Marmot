package node

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/session"
)

// deadHost forwards to an exit until it is stopped: then its connections
// break and new ones are refused, as when the process on a host exits.
type deadHost struct {
	l     net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

func newDeadHost(t *testing.T, to string) *deadHost {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := &deadHost{l: l}
	t.Cleanup(h.stop)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			d, err := net.Dial("tcp", to)
			if err != nil {
				_ = c.Close()
				continue
			}
			h.mu.Lock()
			h.conns = append(h.conns, c, d)
			h.mu.Unlock()
			dead := &atomic.Bool{}
			go forwardUnlessDead(d, c, dead)
			go forwardUnlessDead(c, d, dead)
		}
	}()
	return h
}

func (h *deadHost) stop() {
	_ = h.l.Close()
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.conns {
		_ = c.Close()
	}
}

// cutUntilChecked is cutPrimary repeated until the failure check reaches its
// confirming dial. The check rightly does nothing when the standby does not
// answer within its grace of a few hundred milliseconds, which on a loaded
// host happens now and then; the next cut is then tried.
func cutUntilChecked(t *testing.T, probe func() error) (*Node, *session.MPSession) {
	t.Helper()
	for range 5 {
		checked := make(chan struct{})
		var once sync.Once
		entry, primary := cutPrimary(t, func() error {
			once.Do(func() { close(checked) })
			return probe()
		})
		select {
		case <-checked:
			return entry, primary
		case <-time.After(5 * time.Second):
			t.Log("the standby did not answer in time, cutting again")
		}
	}
	t.Fatal("the failure was never checked")
	return nil, nil
}

// cutPrimary runs a standby tunnel over two exits, then stops the host of the
// primary one; probe answers the dial that confirms the failure.
func cutPrimary(t *testing.T, probe func() error) (*Node, *session.MPSession) {
	t.Helper()
	entryID, _ := crypto.GenerateIdentity()
	ids := map[string]*crypto.Identity{}
	ports := map[string]uint16{}
	for _, name := range []string{"exit-1", "exit-2"} {
		ids[name], _ = crypto.GenerateIdentity()
		ports[name] = freeLabPort(t)
		startTestNode(t, fmt.Sprintf(`
schema_version = 2
[node]
id = %q
role = "hybrid"
identity_key_file = "unused"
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
  target_port = 9
  protocols = ["tcp"]
`, name, ports[name], config.FormatPublicKey(entryID.PublicKey()), freeLabPort(t)), ids[name])
	}
	primaryHost := newDeadHost(t, fmt.Sprintf("127.0.0.1:%d", ports["exit-1"]))
	remote := primaryHost.l.Addr().String()
	entry, err := New(parse(t, fmt.Sprintf(`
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
  target_port = 9
  protocols = ["tcp"]
`, config.FormatPublicKey(ids["exit-1"].PublicKey()), primaryHost.l.Addr().(*net.TCPAddr).Port,
		config.FormatPublicKey(ids["exit-2"].PublicKey()), ports["exit-2"], freeLabPort(t))), entryID,
		Options{refusalProbe: func(_ context.Context, to netip.AddrPort, _ netip.Addr) error {
			if to.String() == remote {
				return probe()
			}
			return nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	if err = entry.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = entry.Stop() })
	waitPhase06(t, 10*time.Second, func() bool {
		ts := entry.Tunnels()
		return len(ts) == 1 && ts[0].ReadyMembers == 2
	})
	entry.mu.RLock()
	link := entry.tunnels["tun"].links["exit-1"]
	entry.mu.RUnlock()
	primary, ok := link.session().(*session.MPSession)
	if !ok {
		t.Fatal("no primary session")
	}
	// The check only acts on a path that has been acknowledged.
	waitPhase06(t, 10*time.Second, func() bool {
		st := primary.Stats()
		return len(st.Paths) == 1 && st.Paths[0].RTT > 0
	})
	primaryHost.stop()

	return entry, primary
}

// Stop must not return while a failure check is still running: it would be
// left working on a node that is gone.
func TestStopWaitsForTheFailureCheck(t *testing.T) {
	// The dial hangs until released, so that the check is running at Stop.
	release := make(chan struct{})
	let := sync.OnceFunc(func() { close(release) })
	defer let() // before the cleanups stop the nodes
	entry, _ := cutUntilChecked(t, func() error {
		<-release
		return context.Canceled
	})
	stopped := make(chan struct{})
	go func() { _ = entry.Stop(); close(stopped) }()
	select {
	case <-stopped:
		t.Error("Stop returned with the check still running")
	case <-time.After(time.Second):
	}
	let()
	select {
	case <-stopped:
	case <-time.After(15 * time.Second):
		t.Fatal("Stop never returned")
	}
}

// TestCheckFailureReleasesOnlyARefusedPrimary covers the fast release of a
// primary's stranded streams (ADR-0024): it needs the exact endpoint to
// refuse a connection while the standby answers. Anything else is ambiguous
// and keeps the session through its resume window.
func TestCheckFailureReleasesOnlyARefusedPrimary(t *testing.T) {
	for _, tc := range []struct {
		name     string
		probe    error
		released bool
	}{
		{"refused", &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, true},
		{"timeout", context.DeadlineExceeded, false},
		{"answers", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, primary := cutUntilChecked(t, func() error { return tc.probe })
			if !tc.released {
				select {
				case <-primary.Done():
					t.Fatal("ambiguous failure ended the session", primary.Err())
				case <-time.After(300 * time.Millisecond):
				}
				return
			}
			select {
			case <-primary.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("refused primary still holds its streams")
			}
			if !errors.Is(primary.Err(), session.ErrPeerUnavailable) {
				t.Fatal(primary.Err())
			}
		})
	}
}

func TestDialRefusal(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := netip.MustParseAddrPort(l.Addr().String())
	local := netip.MustParseAddr("127.0.0.1")
	if err := dialRefusal(t.Context(), addr, local); err != nil {
		t.Fatal("listening endpoint", err)
	}
	_ = l.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := dialRefusal(ctx, addr, local); err == nil {
		t.Fatal("closed endpoint accepted")
	}
}
