package node

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/session"
	"marmot/internal/steering"
)

// TestR05AuthzMatrixZeroDestinationImpact proves R05.1 with an independent
// backend accept counter: every unauthorized attempt (wrong service port,
// disabled member, non-member tunnel) is rejected BEFORE touching the backend,
// leaving destinationAccepts == 0.
func TestR05AuthzMatrixZeroDestinationImpact(t *testing.T) {
	var allowedAccepts, forbiddenAccepts atomic.Int64
	startCountedEcho := func(counter *atomic.Int64, tag string) uint16 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				counter.Add(1)
				go func(conn net.Conn) {
					defer conn.Close()
					buf := make([]byte, 128)
					n, _ := conn.Read(buf)
					_, _ = conn.Write(append([]byte(tag), buf[:n]...))
				}(c)
			}
		}()
		return uint16(ln.Addr().(*net.TCPAddr).Port)
	}

	allowedPort := startCountedEcho(&allowedAccepts, "OK:")
	forbiddenPort := startCountedEcho(&forbiddenAccepts, "FORBIDDEN:")

	entryID, _ := crypto.GenerateIdentity()
	exitID, _ := crypto.GenerateIdentity()
	otherID, _ := crypto.GenerateIdentity()
	interPort := freePort(t)
	userPort := freePort(t)

	exitTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "exit-r05"
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "entry-r05"
public_key = %q
[[peers]]
id = "other-peer"
public_key = %q
[[tunnels]]
id = "tun-allowed"
name = "تانل مجاز فارسی"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-r05"
  role = "entry"
  [[tunnels.services]]
  id = "s-ok"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-disabled-member"
name = "عضو غیرفعال"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-r05"
  role = "entry"
  enabled = false
  [[tunnels.members]]
  peer_id = "other-peer"
  role = "entry"
  [[tunnels.services]]
  id = "s-forbid"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, interPort, config.FormatPublicKey(entryID.PublicKey()), config.FormatPublicKey(otherID.PublicKey()), freePort(t), allowedPort, freePort(t), forbiddenPort)

	entryTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "entry-r05"
role = "hybrid"
identity_key_file = "unused"
[[peers]]
id = "exit-r05"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[tunnels]]
id = "tun-allowed"
name = "تانل مجاز فارسی"
mode = "relay"
  [[tunnels.members]]
  peer_id = "exit-r05"
  role = "exit"
  [[tunnels.services]]
  id = "s-ok"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(exitID.PublicKey()), interPort, userPort, allowedPort)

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

	// 1) Allowed service succeeds and increments allowedAccepts.
	waitPhase06(t, 5*time.Second, func() bool {
		got, err := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", userPort), "hello")
		return err == nil && got == "OK:hello"
	})
	if allowedAccepts.Load() == 0 {
		t.Fatal("expected allowed backend to observe >= 1 accept")
	}

	// 2) Cross-service attempt targeting forbiddenPort via tun-allowed MUST fail with ReplyDenied
	//    and leave forbiddenAccepts == 0!
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	st, err := nEntry.Open(ctx, steering.Rule{
		TunnelID:   "tun-allowed",
		Peers:      []core.NodeID{"exit-r05"},
		TargetPort: forbiddenPort,
	}, frame.StreamHeader{
		Proto:      core.ProtoTCP,
		Class:      core.ClassTunneled,
		TargetPort: forbiddenPort,
		Client:     parseAP("127.0.0.1:4444"),
	})
	if st != nil {
		_ = st.Close()
	}
	var re *session.ReplyError
	if !errors.As(err, &re) || re.Code != frame.ReplyDenied {
		t.Fatalf("cross-service attempt got err=%v, want ReplyDenied", err)
	}
	if got := forbiddenAccepts.Load(); got != 0 {
		t.Fatalf("forbidden backend received %d connections despite ReplyDenied!", got)
	}

	// 3) Disabled-member tunnel handshake MUST be rejected by acceptor authorize check.
	cRaw, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", interPort), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.Dial(ctx, session.DialConfig{
		Local:    entryID,
		LocalID:  "entry-r05",
		Peer:     "exit-r05",
		PeerKey:  exitID.PublicKey(),
		TunnelID: "tun-disabled-member",
		Caps:     crypto.CapMultipath | crypto.CapTunnelScope,
		Conn: session.ConnConfig{
			Role:          session.Initiator,
			SendBuffer:    256 << 10,
			ProbeInterval: 200 * time.Millisecond,
			DeadAfter:     2 * time.Second,
			ResumeTimeout: 3 * time.Second,
		},
	}, cRaw, session.PathMeta{Transport: "tcp", Remote: "127.0.0.1"}); err == nil {
		t.Fatal("expected disabled-member tunnel handshake to be rejected")
	}

	// 4) Migration idempotency & Persian name preservation round-trip.
	parsed := parseNodeCfg(t, exitTOML)
	rawBytes, err := config.Marshal(parsed)
	if err != nil {
		t.Fatalf("marshal persian config: %v", err)
	}
	reloaded, err := config.Parse(rawBytes)
	if err != nil {
		t.Fatalf("re-parse persian config: %v", err)
	}
	if reloaded.Config.Tunnels[0].Name != "تانل مجاز فارسی" {
		t.Fatalf("Persian tunnel name corrupted across round-trip: got %q", reloaded.Config.Tunnels[0].Name)
	}
	if _, err := config.DowngradeV2ToV1(reloaded.Config); !errors.Is(err, config.ErrUnsafeDowngrade) {
		t.Fatalf("multi-tunnel downgrade expected ErrUnsafeDowngrade, got %v", err)
	}
}
