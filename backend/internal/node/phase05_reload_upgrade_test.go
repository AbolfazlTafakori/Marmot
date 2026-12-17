package node

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/session"
	"marmot/internal/transport"
)

// TestPhase05HundredReloadsZeroResetOnUntouchedTunnel verifies Section 4.5:
// With two independent tunnels (tun-a, tun-b) on the same peer pair, 100
// consecutive live reloads mutating tun-a (hot quota/name/weight updates and
// structural enable/disable toggles) must cause ZERO resets, ZERO reconnects
// (same SessionID throughout), and identical end-to-end SHA-256 on a long-lived
// TCP stream running over tun-b.
func TestPhase05HundredReloadsZeroResetOnUntouchedTunnel(t *testing.T) {
	backendA := startTaggedTCPEcho(t, "A:")
	backendB := startTaggedTCPEcho(t, "B:")

	entryID, _ := crypto.GenerateIdentity()
	exitID, _ := crypto.GenerateIdentity()
	interPort := freePort(t)
	userPortA := freePort(t)
	userPortB := freePort(t)

	makeEntryTOML := func(aName string, aQuota string, aWeight int, aEnabled bool) string {
		return fmt.Sprintf(`
schema_version = 2
[node]
id = "entry-r100"
role = "hybrid"
identity_key_file = "unused"
[session]
version = 2
probe_interval = "200ms"
[[peers]]
id = "exit-r100"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[tunnels]]
id = "tun-a"
name = %q
enabled = %v
mode = "relay"
  [tunnels.policy]
  quota = %q
  [[tunnels.members]]
  peer_id = "exit-r100"
  role = "exit"
  weight = %d
  [[tunnels.services]]
  id = "svc-a"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-b"
name = "Untouched B"
mode = "relay"
  [[tunnels.members]]
  peer_id = "exit-r100"
  role = "exit"
  weight = 1
  [[tunnels.services]]
  id = "svc-b"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(exitID.PublicKey()), interPort,
			aName, aEnabled, aQuota, aWeight, userPortA, backendA,
			userPortB, backendB)
	}

	exitTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "exit-r100"
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "entry-r100"
public_key = %q
[[tunnels]]
id = "tun-a"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-r100"
  role = "entry"
  [[tunnels.services]]
  id = "svc-a"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-b"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-r100"
  role = "entry"
  [[tunnels.services]]
  id = "svc-b"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, interPort, config.FormatPublicKey(entryID.PublicKey()),
		freePort(t), backendA, freePort(t), backendB)

	_ = startTestNode(t, exitTOML, exitID)
	entry := startTestNode(t, makeEntryTOML("A-0", "10MiB", 1, true), entryID)
	waitTunnelsReady(t, entry, []string{"tun-a", "tun-b"}, 10*time.Second)

	// Record tun-b's initial SessionID before 100 reloads.
	initialSessB := entry.tunnels["tun-b"].links["exit-r100"].session()
	if initialSessB == nil {
		t.Fatal("tun-b has no active session")
	}
	initialSessBID := initialSessB.ID()

	// Open a long-lived TCP stream on tun-b and stream continuously across all 100 reloads.
	connB, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", userPortB), 3*time.Second)
	if err != nil {
		t.Fatalf("dial tun-b: %v", err)
	}
	defer connB.Close()
	_ = connB.SetDeadline(time.Now().Add(30 * time.Second))

	wantHash := sha256.New()
	gotHash := sha256.New()

	for i := range 100 {
		// Mix hot in-place updates (80%) and structural disable/enable toggles on tun-a (20%).
		enabled := i%10 != 5
		quota := fmt.Sprintf("%dMiB", 10+(i%5))
		weight := 1 + (i % 7)
		nextCfg := parse(t, makeEntryTOML(fmt.Sprintf("A-%d", i+1), quota, weight, enabled))
		if err := entry.Reload(nextCfg); err != nil {
			t.Fatalf("reload %d failed: %v", i, err)
		}

		// Verify live chunk on tun-b after every single reload.
		chunk := []byte(fmt.Sprintf("reload-chunk-%03d-payload!", i))
		want := append([]byte("B:"), chunk...)
		wantHash.Write(want)

		if _, err := connB.Write(chunk); err != nil {
			t.Fatalf("tun-b write failed at reload %d (reset!): %v", i, err)
		}
		got := make([]byte, len(want))
		if _, err := io.ReadFull(connB, got); err != nil {
			t.Fatalf("tun-b read failed at reload %d (reset!): %v", i, err)
		}
		gotHash.Write(got)
	}

	if hex.EncodeToString(wantHash.Sum(nil)) != hex.EncodeToString(gotHash.Sum(nil)) {
		t.Fatal("tun-b end-to-end SHA-256 mismatch across 100 reloads")
	}
	afterSessB := entry.tunnels["tun-b"].links["exit-r100"].session()
	if afterSessB == nil || afterSessB.ID() != initialSessBID {
		t.Fatalf("tun-b reconnected during 100 reloads of tun-a: before=%x after=%v", initialSessBID, afterSessB)
	}
}

// TestPhase05FourWayVersionCompatibilityMatrix verifies Section 4.6:
// All 4 combinations of legacy (no CapTunnelScope / empty TunnelID) and new
// (CapTunnelScope / scoped TunnelID) initiator & responder handshakes behave
// deterministically without breaking legacy peers or accepting unauthorized scopes.
func TestPhase05FourWayVersionCompatibilityMatrix(t *testing.T) {
	initID, _ := crypto.GenerateIdentity()
	respID, _ := crypto.GenerateIdentity()

	cases := []struct {
		name       string
		initCaps   uint32
		initTunnel core.NodeID
		respCaps   uint32
		respAuth   func(peer, tid core.NodeID) bool
		wantOK     bool
	}{
		{
			name:     "old_initiator_old_responder",
			initCaps: crypto.CapMultipath,
			respCaps: crypto.CapMultipath,
			wantOK:   true,
		},
		{
			name:       "new_initiator_legacy_session_to_old_responder",
			initCaps:   crypto.CapMultipath | crypto.CapTunnelScope,
			initTunnel: "",
			respCaps:   crypto.CapMultipath,
			wantOK:     true,
		},
		{
			name:     "old_initiator_to_new_responder",
			initCaps: crypto.CapMultipath,
			respCaps: crypto.CapMultipath | crypto.CapTunnelScope,
			respAuth: func(_, tid core.NodeID) bool { return tid == "" || tid == "tun-1" },
			wantOK:   true,
		},
		{
			name:       "new_initiator_to_new_responder_authorized",
			initCaps:   crypto.CapMultipath | crypto.CapTunnelScope,
			initTunnel: "tun-1",
			respCaps:   crypto.CapMultipath | crypto.CapTunnelScope,
			respAuth:   func(_, tid core.NodeID) bool { return tid == "tun-1" },
			wantOK:     true,
		},
		{
			name:       "new_initiator_to_new_responder_unauthorized_rejected",
			initCaps:   crypto.CapMultipath | crypto.CapTunnelScope,
			initTunnel: "tun-forbidden",
			respCaps:   crypto.CapMultipath | crypto.CapTunnelScope,
			respAuth:   func(_, tid core.NodeID) bool { return tid == "tun-1" },
			wantOK:     false,
		},
	}

	tp, err := transport.Get("tcp")
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			port := freePort(t)
			ln, err := tp.Listen(context.Background(), transport.ListenConfig{
				Addr: netip.MustParseAddrPort(fmt.Sprintf("127.0.0.1:%d", port)),
			})
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()

			pk, err := session.NewPeerKeys(map[core.NodeID]ed25519.PublicKey{"init": initID.PublicKey()})
			if err != nil {
				t.Fatal(err)
			}
			acc, err := session.NewAcceptor(session.AcceptorConfig{
				Local:     respID,
				Peers:     pk,
				Caps:      tc.respCaps,
				Conn:      session.ConnConfig{Role: session.Responder, SendBuffer: 1 << 20, ProbeInterval: time.Second, DeadAfter: 3 * time.Second, ResumeTimeout: 5 * time.Second},
				OnSession: func(session.PeerSession) {},
				Authorize: tc.respAuth,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer acc.Close()

			go func() {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				_ = acc.Handle(context.Background(), c, session.PathMeta{Transport: "tcp"})
			}()

			conn, err := tp.Dial(context.Background(), transport.Endpoint{
				Addr: netip.MustParseAddrPort(fmt.Sprintf("127.0.0.1:%d", port)),
			}, netip.Addr{})
			if err != nil {
				t.Fatal(err)
			}
			sess, err := session.Dial(context.Background(), session.DialConfig{
				Local:    initID,
				LocalID:  "init",
				Peer:     "resp",
				TunnelID: tc.initTunnel,
				PeerKey:  respID.PublicKey(),
				Caps:     tc.initCaps,
				Conn:     session.ConnConfig{Role: session.Initiator, SendBuffer: 1 << 20, ProbeInterval: time.Second, DeadAfter: 3 * time.Second, ResumeTimeout: 5 * time.Second},
			}, conn, session.PathMeta{Transport: "tcp"})
			if tc.wantOK {
				if err != nil {
					t.Fatalf("expected handshake OK, got %v", err)
				}
				if sess.TunnelID() != tc.initTunnel {
					t.Fatalf("TunnelID=%q want %q", sess.TunnelID(), tc.initTunnel)
				}
				_ = sess.Close()
			} else if err == nil {
				_ = sess.Close()
				t.Fatal("expected unauthorized handshake to fail, but it succeeded")
			}
		})
	}
}
