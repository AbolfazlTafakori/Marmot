package node

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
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

// TestR07HundredSelectiveReloadsPreserveTCPAndUDP proves R07.5:
// Across 100 selective reloads on tun-a (including hot updates, lane changes,
// enable/disable toggles, and intentional bind-conflict failures), an already-
// open TCP stream AND an already-open sequenced UDP flow on tun-b MUST survive
// with ZERO resets, ZERO reconnects (backend tcpAccepts == 1, same SessionID),
// and exact end-to-end payload integrity.
func TestR07HundredSelectiveReloadsPreserveTCPAndUDP(t *testing.T) {
	var tcpAcceptsB atomic.Int64
	lnB, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lnB.Close() })
	go func() {
		for {
			c, err := lnB.Accept()
			if err != nil {
				return
			}
			tcpAcceptsB.Add(1)
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	backendTCPB := uint16(lnB.Addr().(*net.TCPAddr).Port)

	var udpRecvB atomic.Int64
	uechoB, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = uechoB.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, from, err := uechoB.ReadFromUDP(buf)
			if err != nil {
				return
			}
			udpRecvB.Add(1)
			_, _ = uechoB.WriteToUDP(buf[:n], from)
		}
	}()
	backendUDPB := uint16(uechoB.LocalAddr().(*net.UDPAddr).Port)

	backendA := startTaggedTCPEcho(t, "A:")
	busyLn, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = busyLn.Close() })
	busyPort := uint16(busyLn.Addr().(*net.TCPAddr).Port)

	entryID, _ := crypto.GenerateIdentity()
	exitID, _ := crypto.GenerateIdentity()
	interPort := freePort(t)
	userPortA := freePort(t)
	userPortTCPB := freePort(t)
	userPortUDPB := freeUDPPort(t)

	makeEntryTOML := func(aName string, aPort uint16, aQuota string, aWeight int, aEnabled bool) string {
		return fmt.Sprintf(`
schema_version = 2
[node]
id = "entry-r07"
role = "hybrid"
identity_key_file = "unused"
[session]
version = 2
probe_interval = "200ms"
[[peers]]
id = "exit-r07"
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
  peer_id = "exit-r07"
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
  peer_id = "exit-r07"
  role = "exit"
  weight = 1
  [[tunnels.services]]
  id = "svc-b-tcp"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
  [[tunnels.services]]
  id = "svc-b-udp"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["udp"]
`, config.FormatPublicKey(exitID.PublicKey()), interPort,
			aName, aEnabled, aQuota, aWeight, aPort, backendA,
			userPortTCPB, backendTCPB, userPortUDPB, backendUDPB)
	}

	exitTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "exit-r07"
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "entry-r07"
public_key = %q
[[tunnels]]
id = "tun-a"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-r07"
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
  peer_id = "entry-r07"
  role = "entry"
  [[tunnels.services]]
  id = "svc-b-tcp"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
  [[tunnels.services]]
  id = "svc-b-udp"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["udp"]
`, interPort, config.FormatPublicKey(entryID.PublicKey()),
		freePort(t), backendA,
		freePort(t), backendTCPB,
		freeUDPPort(t), backendUDPB)

	exit := startTestNode(t, exitTOML, exitID)
	entry := startTestNode(t, makeEntryTOML("A-0", userPortA, "10MiB", 1, true), entryID)
	waitTunnelsReady(t, entry, []string{"tun-a", "tun-b"}, 10*time.Second)

	initialSessB := entry.tunnels["tun-b"].links["exit-r07"].session()
	if initialSessB == nil {
		t.Fatal("tun-b has no active session")
	}
	initialSessBID := initialSessB.ID()

	// 1) Open pre-existing TCP connection on tun-b.
	connB, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", userPortTCPB), 3*time.Second)
	if err != nil {
		t.Fatalf("dial tun-b tcp: %v", err)
	}
	defer connB.Close()
	_ = connB.SetDeadline(time.Now().Add(30 * time.Second))

	// 2) Open pre-existing sequenced UDP stream on tun-b.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	udpSt, err := entry.Open(ctx, steering.Rule{
		TunnelID:   "tun-b",
		Port:       userPortUDPB,
		TargetPort: backendUDPB,
		Class:      core.ClassTunneled,
		Protos:     []core.Proto{core.ProtoUDP},
		Peers:      []core.NodeID{"exit-r07"},
	}, frame.StreamHeader{
		Proto:      core.ProtoUDP,
		Class:      core.ClassTunneled,
		TargetPort: backendUDPB,
		Client:     netip.MustParseAddrPort("203.0.113.77:51007"),
	})
	cancel()
	if err != nil {
		t.Fatalf("open tun-b udp: %v", err)
	}
	defer udpSt.Close()

	wantHash := sha256.New()
	gotHash := sha256.New()
	scratch := make([]byte, 2+frame.MaxDatagram)
	rbuf := make([]byte, frame.MaxDatagram)
	bindErrors := 0

	for i := range 100 {
		enabled := i%10 != 5
		portA := userPortA
		expectBindErr := false
		if i%20 == 7 {
			// Inject a real bind conflict on tun-a.
			portA = busyPort
			expectBindErr = true
		}
		nextCfg := parse(t, makeEntryTOML(fmt.Sprintf("A-%d", i+1), portA, fmt.Sprintf("%dMiB", 10+(i%5)), 1+(i%7), enabled))
		err := entry.Reload(nextCfg)
		if expectBindErr {
			if err == nil {
				t.Fatalf("reload %d: expected bind error on busy port %d", i, busyPort)
			}
			bindErrors++
		} else if err != nil {
			t.Fatalf("reload %d: unexpected error: %v", i, err)
		}

		// Verify TCP stream on tun-b stays alive with zero reset/reconnect.
		chunk := []byte(fmt.Sprintf("r07-tcp-chunk-%04d|", i))
		wantHash.Write(chunk)
		if _, err := connB.Write(chunk); err != nil {
			t.Fatalf("tcp write on tun-b after reload %d: %v", i, err)
		}
		got := make([]byte, len(chunk))
		if _, err := io.ReadFull(connB, got); err != nil {
			t.Fatalf("tcp read on tun-b after reload %d: %v", i, err)
		}
		gotHash.Write(got)

		// Verify sequenced UDP flow on tun-b stays alive.
		upkt := make([]byte, 32)
		binary.BigEndian.PutUint32(upkt[0:4], uint32(i))
		copy(upkt[4:], []byte("r07-udp-seq"))
		if err := session.WriteDatagram(udpSt, scratch, upkt); err != nil {
			t.Fatalf("udp write on tun-b after reload %d: %v", i, err)
		}
		_ = udpSt.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, err := session.ReadDatagram(udpSt, rbuf)
		if err != nil || n != len(upkt) || !bytes.Equal(rbuf[:n], upkt) {
			t.Fatalf("udp read on tun-b after reload %d: n=%d err=%v", i, n, err)
		}
	}

	if bindErrors != 5 {
		t.Fatalf("expected 5 injected bind conflicts, got %d", bindErrors)
	}
	if !bytes.Equal(wantHash.Sum(nil), gotHash.Sum(nil)) {
		t.Fatal("tun-b TCP SHA-256 mismatch across 100 selective reloads")
	}
	if got := tcpAcceptsB.Load(); got != 1 {
		t.Fatalf("tun-b backend observed %d TCP accepts, want 1 (zero reconnects)", got)
	}
	if got := udpRecvB.Load(); got != 100 {
		t.Fatalf("tun-b backend observed %d UDP packets, want 100", got)
	}
	if curSess := entry.tunnels["tun-b"].links["exit-r07"].session(); curSess == nil || curSess.ID() != initialSessBID {
		t.Fatalf("tun-b SessionID changed across 100 reloads on tun-a")
	}
	if os.Getenv("MARMOT_MIXED_LOAD") == "1" {
		defer func() {
			a := initialSessB.Stats()
			t.Logf("mixed backend UDP received=%d/3000 entry native sent/received=%d/%d", udpRecvB.Load()-100, a.DatagramsSent, a.DatagramsRecv)
			for _, ss := range exit.acceptor.Sessions() {
				if ss.ID() == initialSessBID {
					b := ss.Stats()
					t.Logf("exit native sent/received=%d/%d", b.DatagramsSent, b.DatagramsRecv)
				}
			}
		}()
		runMixedTraffic(t, userPortTCPB, userPortUDPB, func(i int) {
			next := parse(t, makeEntryTOML(fmt.Sprintf("load-%d", i), userPortA, "10MiB", i%5+1, i%10 != 5))
			if err := entry.Reload(next); err != nil {
				t.Fatal(err)
			}
		})
		if tcpAcceptsB.Load() != 6 || udpRecvB.Load() != 3100 {
			t.Fatalf("total backend accepts=%d UDP=%d", tcpAcceptsB.Load(), udpRecvB.Load())
		}
		if current := entry.tunnels["tun-b"].links["exit-r07"].session(); current == nil || current.ID() != initialSessBID {
			t.Fatal("mixed load changed sibling session")
		}
	}
}
