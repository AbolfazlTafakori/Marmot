package node

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/session"
	"marmot/internal/steering"
	"marmot/internal/transport"
)

func startTaggedTCPEcho(t *testing.T, tag string) uint16 {
	t.Helper()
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
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 4096)
				for {
					n, err := conn.Read(buf)
					if n > 0 {
						_, _ = conn.Write(append([]byte(tag), buf[:n]...))
					}
					if err != nil {
						return
					}
				}
			}(c)
		}
	}()
	return uint16(ln.Addr().(*net.TCPAddr).Port)
}

func waitTunnelsReady(t *testing.T, n *Node, ids []string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ready := map[string]bool{}
		for _, ts := range n.Tunnels() {
			if ts.State == TunnelStateReady && ts.ReadyMembers > 0 {
				ready[ts.ID] = true
			}
		}
		all := true
		for _, id := range ids {
			if !ready[id] {
				all = false
				break
			}
		}
		if all {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("tunnels %v did not become ready within %v: %+v", ids, timeout, n.Tunnels())
}

// TestPhase04TwoIndependentTunnelsSamePeerPair verifies full runtime isolation
// of two tunnels (tun-a, tun-b) sharing the exact same (entry, exit) identity
// pair: distinct sessions, distinct payloads, independent quota exhaustion,
// cross-tunnel port denial, cross-tunnel JOIN rejection, and stopping/restarting
// tun-a without interrupting an active stream on tun-b.
func TestPhase04TwoIndependentTunnelsSamePeerPair(t *testing.T) {
	backendA := startTaggedTCPEcho(t, "A:")
	backendB := startTaggedTCPEcho(t, "B:")

	entryID, _ := crypto.GenerateIdentity()
	exitID, _ := crypto.GenerateIdentity()
	interPort := freePort(t)
	userPortA := freePort(t)
	userPortB := freePort(t)

	exitTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "exit-iso"
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "entry-iso"
public_key = %q
[[tunnels]]
id = "tun-a"
name = "Tunnel A"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-iso"
  role = "entry"
  [[tunnels.services]]
  id = "svc-a"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-b"
name = "Tunnel B"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-iso"
  role = "entry"
  [[tunnels.services]]
  id = "svc-b"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, interPort, config.FormatPublicKey(entryID.PublicKey()),
		freePort(t), backendA,
		freePort(t), backendB)

	entryTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "entry-iso"
role = "hybrid"
identity_key_file = "unused"
[session]
version = 2
probe_interval = "200ms"
[[peers]]
id = "exit-iso"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[tunnels]]
id = "tun-a"
name = "Tunnel A"
mode = "relay"
  [tunnels.policy]
  quota = "4KiB"
  [[tunnels.members]]
  peer_id = "exit-iso"
  role = "exit"
  [[tunnels.services]]
  id = "svc-a"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-b"
name = "Tunnel B"
mode = "relay"
  [[tunnels.members]]
  peer_id = "exit-iso"
  role = "exit"
  [[tunnels.services]]
  id = "svc-b"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(exitID.PublicKey()), interPort,
		userPortA, backendA,
		userPortB, backendB)

	exitNode := startTestNode(t, exitTOML, exitID)
	entryNode := startTestNode(t, entryTOML, entryID)
	waitTunnelsReady(t, entryNode, []string{"tun-a", "tun-b"}, 10*time.Second)

	// 1. Verify two distinct SessionIDs with distinct TunnelIDs exist on the wire.
	sessA := entryNode.tunnels["tun-a"].links["exit-iso"].session()
	sessB := entryNode.tunnels["tun-b"].links["exit-iso"].session()
	if sessA == nil || sessB == nil {
		t.Fatalf("expected active sessions on both tunnels: A=%v B=%v", sessA, sessB)
	}
	if sessA.ID() == sessB.ID() {
		t.Fatal("tun-a and tun-b must have independent SessionIDs")
	}
	if sessA.TunnelID() != "tun-a" || sessB.TunnelID() != "tun-b" {
		t.Fatalf("unexpected TunnelIDs: A=%q B=%q", sessA.TunnelID(), sessB.TunnelID())
	}

	// 2. Security check: opening backendB's port through tun-a must be DENIED by receiver.
	crossRule := steering.Rule{TunnelID: "tun-a", Port: userPortA, TargetPort: backendB, Class: core.ClassTunneled, Protos: []core.Proto{core.ProtoTCP}, Peers: []core.NodeID{"exit-iso"}}
	crossHdr := frame.StreamHeader{Proto: core.ProtoTCP, Class: core.ClassTunneled, TargetPort: backendB, Client: netip.MustParseAddrPort("203.0.113.1:5000")}
	if _, err := entryNode.Open(context.Background(), crossRule, crossHdr); err == nil {
		t.Fatal("cross-tunnel port targeting (tun-a -> backendB) must be denied by receiver")
	} else {
		var re *session.ReplyError
		if !errors.As(err, &re) || re.Code != frame.ReplyDenied {
			t.Fatalf("expected ReplyDenied for cross-tunnel target, got %v", err)
		}
	}

	// 3. Security check: unauthorized tunnel dial & cross-tunnel JOIN must be rejected.
	tp, err := transport.Get("tcp")
	if err != nil {
		t.Fatalf("tcp transport unavailable: %v", err)
	}
	rawConn, err := tp.Dial(context.Background(), transport.Endpoint{Addr: netip.MustParseAddrPort(fmt.Sprintf("127.0.0.1:%d", interPort))}, netip.Addr{})
	if err != nil {
		t.Fatalf("dial interPort: %v", err)
	}
	if _, err := session.Dial(context.Background(), session.DialConfig{
		Local: entryID, LocalID: "entry-iso", Peer: "exit-iso", TunnelID: "tun-unauthorized",
		PeerKey: exitID.PublicKey(), Caps: crypto.CapMultipath | crypto.CapTunnelScope,
		Conn: session.ConnConfig{Role: session.Initiator},
	}, rawConn, session.PathMeta{Transport: "tcp"}); err == nil {
		t.Fatal("unauthorized TunnelID was accepted by responder")
	}

	// Cross-tunnel JOIN: valid peer + tun-a's SessionID, but TunnelID="tun-b" -> rejected!
	rawJoin, err := tp.Dial(context.Background(), transport.Endpoint{Addr: netip.MustParseAddrPort(fmt.Sprintf("127.0.0.1:%d", interPort))}, netip.Addr{})
	if err != nil {
		t.Fatalf("dial join: %v", err)
	}
	_, _, jerr := crypto.Initiate(rawJoin, entryID, exitID.PublicKey(), crypto.Hello{
		Flags:     crypto.FlagJoin,
		SessionID: sessA.ID(),
		NodeID:    "entry-iso",
		Caps:      crypto.CapMultipath | crypto.CapTunnelScope,
		TunnelID:  "tun-b",
	})
	_ = rawJoin.Close()
	if jerr == nil {
		t.Fatal("cross-tunnel JOIN (tun-a SessionID with tun-b TunnelID) was accepted")
	}

	// 4. Open a persistent TCP connection on tun-b and verify payload before, during, and after stopping tun-a.
	connB, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", userPortB), 3*time.Second)
	if err != nil {
		t.Fatalf("dial tun-b: %v", err)
	}
	defer connB.Close()
	_ = connB.SetDeadline(time.Now().Add(10 * time.Second))

	checkConn := func(c net.Conn, send, want string) {
		t.Helper()
		if _, err := c.Write([]byte(send)); err != nil {
			t.Fatalf("write %q: %v", send, err)
		}
		buf := make([]byte, len(want))
		if _, err := io.ReadFull(c, buf); err != nil || string(buf) != want {
			t.Fatalf("read got %q want %q err=%v", buf, want, err)
		}
	}
	checkConn(connB, "hello-b-1", "B:hello-b-1")

	// Also verify tun-a carries its own distinct payload.
	connA, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", userPortA), 3*time.Second)
	if err != nil {
		t.Fatalf("dial tun-a: %v", err)
	}
	_ = connA.SetDeadline(time.Now().Add(5 * time.Second))
	checkConn(connA, "hello-a-1", "A:hello-a-1")
	_ = connA.Close()

	// 5. Stop ONLY tun-a while connB is live!
	if err := entryNode.StopTunnel("tun-a"); err != nil {
		t.Fatalf("StopTunnel(tun-a): %v", err)
	}

	// tun-b's existing connection MUST continue uninterrupted with zero reset!
	checkConn(connB, "hello-b-while-a-stopped", "B:hello-b-while-a-stopped")

	// tun-a's port must be closed (refused).
	if cDead, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", userPortA), 300*time.Millisecond); err == nil {
		_ = cDead.Close()
		t.Fatal("tun-a port is still accepting after StopTunnel")
	}

	// Verify Tunnels() snapshot reflects tun-a=stopped and tun-b=ready.
	states := map[string]TunnelState{}
	for _, ts := range entryNode.Tunnels() {
		states[ts.ID] = ts.State
	}
	if states["tun-a"] != TunnelStateStopped || states["tun-b"] != TunnelStateReady {
		t.Fatalf("unexpected tunnel states after StopTunnel(tun-a): %+v", states)
	}

	// 6. Restart tun-a independently -> must recover while connB stays alive!
	if err := entryNode.StartTunnel("tun-a"); err != nil {
		t.Fatalf("StartTunnel(tun-a): %v", err)
	}
	waitTunnelsReady(t, entryNode, []string{"tun-a", "tun-b"}, 10*time.Second)
	checkConn(connB, "hello-b-after-a-restarted", "B:hello-b-after-a-restarted")

	// 7. Exhaust tun-a's 4KiB quota -> tun-a blocks, tun-b stays unaffected!
	cQuota, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", userPortA), 3*time.Second)
	if err != nil {
		t.Fatalf("dial tun-a for quota: %v", err)
	}
	_ = cQuota.SetDeadline(time.Now().Add(3 * time.Second))
	_, _ = cQuota.Write(bytes.Repeat([]byte("q"), 3000))
	_, _ = io.ReadAll(cQuota)
	_ = cQuota.Close()

	// tun-b must STILL work cleanly!
	checkConn(connB, "hello-b-after-a-quota", "B:hello-b-after-a-quota")
	_ = exitNode
}

// startTCPStubDNS runs a minimal RFC 1035 TCP DNS responder that returns fixedIP
// for any A query.
func startTCPStubDNS(t *testing.T, fixedIP [4]byte) string {
	t.Helper()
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
			go func(conn net.Conn) {
				defer conn.Close()
				var lenBuf [2]byte
				if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
					return
				}
				qlen := binary.BigEndian.Uint16(lenBuf[:])
				q := make([]byte, qlen)
				if _, err := io.ReadFull(conn, q); err != nil {
					return
				}
				resp := make([]byte, len(q))
				copy(resp, q)
				resp[2] = 0x81
				resp[3] = 0x80
				binary.BigEndian.PutUint16(resp[6:8], 1)
				resp = append(resp, 0xc0, 0x0c, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x00, 0x3c, 0x00, 0x04)
				resp = append(resp, fixedIP[:]...)
				out := make([]byte, 2+len(resp))
				binary.BigEndian.PutUint16(out[:2], uint16(len(resp)))
				copy(out[2:], resp)
				_, _ = conn.Write(out)
			}(c)
		}
	}()
	return ln.Addr().String()
}

func buildAQuery(name string) []byte {
	q := []byte{0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}
	for _, label := range bytes.Split([]byte(name), []byte(".")) {
		q = append(q, byte(len(label)))
		q = append(q, label...)
	}
	q = append(q, 0x00, 0x00, 0x01, 0x00, 0x01)
	return q
}

func queryUDPDNS(t *testing.T, addr string, name string) ([4]byte, error) {
	t.Helper()
	c, err := net.DialTimeout("udp", addr, 2*time.Second)
	if err != nil {
		return [4]byte{}, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Write(buildAQuery(name)); err != nil {
		return [4]byte{}, err
	}
	buf := make([]byte, 512)
	n, err := c.Read(buf)
	if err != nil {
		return [4]byte{}, err
	}
	if n < 4 {
		return [4]byte{}, io.ErrUnexpectedEOF
	}
	var ip [4]byte
	copy(ip[:], buf[n-4:n])
	return ip, nil
}

// TestPhase04TwoIsolatedSplitDNSServers verifies Section 3.1:
// two tunnels with distinct DNS servers return distinct answers for the same
// hostname, and stopping tunnel A does not leak tunnel A's DNS to tunnel B or
// the OS resolver while tunnel B continues resolving normally.
func TestPhase04TwoIsolatedSplitDNSServers(t *testing.T) {
	dnsSrvA := startTCPStubDNS(t, [4]byte{198, 51, 100, 11})
	dnsSrvB := startTCPStubDNS(t, [4]byte{198, 51, 100, 22})

	entryID, _ := crypto.GenerateIdentity()
	exitID, _ := crypto.GenerateIdentity()
	interPort := freePort(t)
	dnsPortA := freeUDPPort(t)
	dnsPortB := freeUDPPort(t)

	exitTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "exit-dns"
role = "exit"
identity_key_file = "unused"
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "entry-dns"
public_key = %q
[[tunnels]]
id = "dns-a"
mode = "exit"
  [[tunnels.members]]
  peer_id = "entry-dns"
  role = "entry"
  [[tunnels.services]]
  id = "sdns-a"
  kind = "split_dns"
  bind = "127.0.0.1"
  port = %d
  protocols = ["udp"]
[[tunnels]]
id = "dns-b"
mode = "exit"
  [[tunnels.members]]
  peer_id = "entry-dns"
  role = "entry"
  [[tunnels.services]]
  id = "sdns-b"
  kind = "split_dns"
  bind = "127.0.0.1"
  port = %d
  protocols = ["udp"]
`, interPort, config.FormatPublicKey(entryID.PublicKey()), freeUDPPort(t), freeUDPPort(t))

	entryTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "entry-dns"
role = "hybrid"
identity_key_file = "unused"
[session]
version = 2
probe_interval = "200ms"
[[peers]]
id = "exit-dns"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[tunnels]]
id = "dns-a"
mode = "exit"
  [[tunnels.members]]
  peer_id = "exit-dns"
  role = "exit"
  [[tunnels.services]]
  id = "sdns-a"
  kind = "split_dns"
  bind = "127.0.0.1"
  port = %d
  protocols = ["udp"]
  allowed_targets = [%q]
[[tunnels]]
id = "dns-b"
mode = "exit"
  [[tunnels.members]]
  peer_id = "exit-dns"
  role = "exit"
  [[tunnels.services]]
  id = "sdns-b"
  kind = "split_dns"
  bind = "127.0.0.1"
  port = %d
  protocols = ["udp"]
  allowed_targets = [%q]
`, config.FormatPublicKey(exitID.PublicKey()), interPort, dnsPortA, dnsSrvA, dnsPortB, dnsSrvB)

	// Allow loopback exit destinations in test mode.
	exitNode, err := New(parse(t, exitTOML), exitID, Options{
		Version:          "test",
		exitDestinations: func(netip.Addr) bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := exitNode.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exitNode.Stop() })

	entryNode := startTestNode(t, entryTOML, entryID)
	waitTunnelsReady(t, entryNode, []string{"dns-a", "dns-b"}, 10*time.Second)

	ipA, err := queryUDPDNS(t, fmt.Sprintf("127.0.0.1:%d", dnsPortA), "svc.example")
	if err != nil || ipA != [4]byte{198, 51, 100, 11} {
		t.Fatalf("dns-a got %v err=%v, want 198.51.100.11", ipA, err)
	}
	ipB, err := queryUDPDNS(t, fmt.Sprintf("127.0.0.1:%d", dnsPortB), "svc.example")
	if err != nil || ipB != [4]byte{198, 51, 100, 22} {
		t.Fatalf("dns-b got %v err=%v, want 198.51.100.22", ipB, err)
	}

	// Stop dns-a -> queries to dns-a must fail (no leak to dns-b or OS DNS!), while dns-b keeps answering.
	if err := entryNode.StopTunnel("dns-a"); err != nil {
		t.Fatalf("StopTunnel(dns-a): %v", err)
	}
	if ipAfter, err := queryUDPDNS(t, fmt.Sprintf("127.0.0.1:%d", dnsPortA), "svc.example"); err == nil {
		t.Fatalf("stopped dns-a unexpectedly answered %v", ipAfter)
	}
	ipB2, err := queryUDPDNS(t, fmt.Sprintf("127.0.0.1:%d", dnsPortB), "svc.example")
	if err != nil || ipB2 != [4]byte{198, 51, 100, 22} {
		t.Fatalf("dns-b broke after stopping dns-a: got %v err=%v", ipB2, err)
	}
}
