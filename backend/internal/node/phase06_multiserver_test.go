package node

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/session"
)

func dialTCPExpect(addr, payload string) (string, error) {
	c, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write([]byte(payload)); err != nil {
		return "", err
	}
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
	resp, err := io.ReadAll(c)
	return string(resp), err
}

func waitPhase06(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("condition not met within %v", timeout)
}

func parseNodeCfg(t *testing.T, toml string) *config.Config {
	t.Helper()
	loaded, err := config.Parse([]byte(toml))
	if err != nil {
		t.Fatalf("parse config: %v\n%s", err, toml)
	}
	return loaded.Config
}

// TestPhase06MultiServerOneToThreeBothDialDirections verifies 1-to-3 (I1 ↔ E1/E2/E3)
// in both connection initiation directions:
//   - ingress_initiates: I1 dials E1, E2, E3 outbound
//   - exits_initiate: E1, E2, E3 dial I1 inbound
func TestPhase06MultiServerOneToThreeBothDialDirections(t *testing.T) {
	for _, exitsInitiate := range []bool{false, true} {
		name := "ingress_initiates"
		if exitsInitiate {
			name = "exits_initiate"
		}
		t.Run(name, func(t *testing.T) {
			entryPort, releaseEntry := labPorts(t)
			idI1, _ := crypto.GenerateIdentity()
			pubI1 := config.FormatPublicKey(idI1.PublicKey())
			var i1Listen uint16
			if exitsInitiate {
				i1Listen = entryPort()
			}

			exitIDs := []string{"e1", "e2", "e3"}
			exitPubs := make([]string, 3)
			exitListen := make([]uint16, 3)
			svcPorts := make([]uint16, 3)

			for i := range 3 {
				exitPort, releaseExit := labPorts(t)
				idE, _ := crypto.GenerateIdentity()
				exitPubs[i] = config.FormatPublicKey(idE.PublicKey())
				svcPorts[i] = startTaggedTCPEcho(t, exitIDs[i]+":")

				var sb strings.Builder
				fmt.Fprintf(&sb, "schema_version = 2\n[node]\nid = %q\nrole = \"hybrid\"\nidentity_key_file = \"unused\"\n[panel_integration]\ntarget_host = \"127.0.0.1\"\npreserve_client_ip = \"none\"\n", exitIDs[i])
				if !exitsInitiate {
					exitListen[i] = exitPort()
					fmt.Fprintf(&sb, "[[transport_listen]]\ntransport = \"tcp\"\nport = %d\n", exitListen[i])
					fmt.Fprintf(&sb, "[[peers]]\nid = \"i1\"\npublic_key = %q\nweight = 10\n", pubI1)
				} else {
					fmt.Fprintf(&sb, "[[peers]]\nid = \"i1\"\npublic_key = %q\nweight = 10\nipv4_pool = [\"127.0.0.1\"]\n[[peers.endpoints]]\ntransport = \"tcp\"\nports = [%d]\ndirection = \"outbound\"\n", pubI1, i1Listen)
				}
				fmt.Fprintf(&sb, "[[tunnels]]\nid = \"tun-1to3-%s\"\nname = \"1-to-3-%s\"\nmode = \"relay\"\n[[tunnels.members]]\npeer_id = \"i1\"\nrole = \"entry\"\nweight = 10\n[[tunnels.services]]\nid = \"svc-%d\"\nkind = \"port\"\nport = %d\ntarget_port = %d\nprotocols = [\"tcp\"]\n", exitIDs[i], exitIDs[i], i, exitPort(), svcPorts[i])

				cfgE := parseNodeCfg(t, sb.String())
				nE, err := New(cfgE, idE, Options{})
				if err != nil {
					t.Fatalf("new %s: %v", exitIDs[i], err)
				}
				releaseExit()
				if err := nE.Start(); err != nil {
					t.Fatalf("start %s: %v", exitIDs[i], err)
				}
				t.Cleanup(func() { _ = nE.Stop() })
			}

			var sbI strings.Builder
			sbI.WriteString("schema_version = 2\n[node]\nid = \"i1\"\nrole = \"hybrid\"\nidentity_key_file = \"unused\"\n")
			if exitsInitiate {
				fmt.Fprintf(&sbI, "[[transport_listen]]\ntransport = \"tcp\"\nport = %d\n", i1Listen)
			}
			entryPorts := make([]uint16, 3)
			for i := range 3 {
				entryPorts[i] = entryPort()
				if exitsInitiate {
					fmt.Fprintf(&sbI, "[[peers]]\nid = %q\npublic_key = %q\nweight = 10\n", exitIDs[i], exitPubs[i])
				} else {
					fmt.Fprintf(&sbI, "[[peers]]\nid = %q\npublic_key = %q\nweight = 10\nipv4_pool = [\"127.0.0.1\"]\n[[peers.endpoints]]\ntransport = \"tcp\"\nports = [%d]\ndirection = \"outbound\"\n", exitIDs[i], exitPubs[i], exitListen[i])
				}
			}
			for i := range 3 {
				fmt.Fprintf(&sbI, "[[tunnels]]\nid = \"tun-1to3-%s\"\nname = \"1-to-3-%s\"\nmode = \"relay\"\n[tunnels.policy]\nrouting = \"balanced\"\n[[tunnels.members]]\npeer_id = %q\nrole = \"exit\"\nweight = 10\n[[tunnels.services]]\nid = \"s%d\"\nkind = \"port\"\nport = %d\ntarget_port = %d\nprotocols = [\"tcp\"]\n", exitIDs[i], exitIDs[i], exitIDs[i], i, entryPorts[i], svcPorts[i])
			}
			cfgI1 := parseNodeCfg(t, sbI.String())
			nI1, err := New(cfgI1, idI1, Options{})
			if err != nil {
				t.Fatalf("new i1: %v", err)
			}
			releaseEntry()
			if err := nI1.Start(); err != nil {
				t.Fatalf("start i1: %v", err)
			}
			t.Cleanup(func() { _ = nI1.Stop() })

			for i := range 3 {
				want := exitIDs[i] + ":ping"
				waitPhase06(t, 6*time.Second, func() bool {
					got, err := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", entryPorts[i]), "ping")
					return err == nil && got == want
				})
			}
		})
	}
}

// TestPhase06MultiServerThreeToOneFaultIsolation verifies 3-to-1 (I1/I2/I3 → E1):
// stopping I1 leaves I2 and I3 sessions and traffic completely undisturbed.
func TestPhase06MultiServerThreeToOneFaultIsolation(t *testing.T) {
	idE1, _ := crypto.GenerateIdentity()
	pubE1 := config.FormatPublicKey(idE1.PublicKey())
	e1Listen := freePort(t)
	tp := startTaggedTCPEcho(t, "e1:")

	ingIDs := []string{"i1", "i2", "i3"}
	ingCrypto := make([]*crypto.Identity, 3)
	ingPubs := make([]string, 3)
	for i := range 3 {
		id, _ := crypto.GenerateIdentity()
		ingCrypto[i] = id
		ingPubs[i] = config.FormatPublicKey(id.PublicKey())
	}

	var sbE strings.Builder
	fmt.Fprintf(&sbE, "schema_version = 2\n[node]\nid = \"e1\"\nrole = \"hybrid\"\nidentity_key_file = \"unused\"\n[[transport_listen]]\ntransport = \"tcp\"\nport = %d\n[panel_integration]\ntarget_host = \"127.0.0.1\"\npreserve_client_ip = \"none\"\n", e1Listen)
	for i := range 3 {
		fmt.Fprintf(&sbE, "[[peers]]\nid = %q\npublic_key = %q\nweight = 10\n", ingIDs[i], ingPubs[i])
	}
	sbE.WriteString("[[tunnels]]\nid = \"tun-3to1\"\nname = \"3-to-1\"\nmode = \"relay\"\n")
	for i := range 3 {
		fmt.Fprintf(&sbE, "[[tunnels.members]]\npeer_id = %q\nrole = \"entry\"\nweight = 10\n", ingIDs[i])
	}
	fmt.Fprintf(&sbE, "[[tunnels.services]]\nid = \"svc\"\nkind = \"port\"\nport = %d\ntarget_port = %d\nprotocols = [\"tcp\"]\n", freePort(t), tp)

	cfgE1 := parseNodeCfg(t, sbE.String())
	nE1, err := New(cfgE1, idE1, Options{})
	if err != nil {
		t.Fatalf("new e1: %v", err)
	}
	if err := nE1.Start(); err != nil {
		t.Fatalf("start e1: %v", err)
	}
	t.Cleanup(func() { _ = nE1.Stop() })

	ingNodes := make([]*Node, 3)
	entryPorts := make([]uint16, 3)
	for i := range 3 {
		entryPorts[i] = freePort(t)
		toml := fmt.Sprintf(`
schema_version = 2
[node]
id = %q
role = "hybrid"
identity_key_file = "unused"
[[peers]]
id = "e1"
public_key = %q
weight = 10
ipv4_pool = ["127.0.0.1"]
[[peers.endpoints]]
transport = "tcp"
ports = [%d]
direction = "outbound"
[[tunnels]]
id = "tun-3to1"
name = "3-to-1"
mode = "relay"
[[tunnels.members]]
peer_id = "e1"
role = "exit"
weight = 10
[[tunnels.services]]
id = "svc"
kind = "port"
port = %d
target_port = %d
protocols = ["tcp"]
`, ingIDs[i], pubE1, e1Listen, entryPorts[i], tp)
		cfgI := parseNodeCfg(t, toml)
		nI, err := New(cfgI, ingCrypto[i], Options{})
		if err != nil {
			t.Fatalf("new %s: %v", ingIDs[i], err)
		}
		if err := nI.Start(); err != nil {
			t.Fatalf("start %s: %v", ingIDs[i], err)
		}
		ingNodes[i] = nI
		if i > 0 {
			nCopy := nI
			t.Cleanup(func() { _ = nCopy.Stop() })
		}
	}

	for i := range 3 {
		waitPhase06(t, 5*time.Second, func() bool {
			got, err := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", entryPorts[i]), ingIDs[i])
			return err == nil && got == "e1:"+ingIDs[i]
		})
	}

	// Kill I1; I2 and I3 must remain 100% healthy.
	if err := ingNodes[0].Stop(); err != nil {
		t.Fatalf("stop i1: %v", err)
	}
	for i := 1; i < 3; i++ {
		for range 5 {
			got, err := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", entryPorts[i]), "after")
			if err != nil || got != "e1:after" {
				t.Fatalf("ingress %s disrupted after I1 stopped: got=%q err=%v", ingIDs[i], got, err)
			}
		}
	}
}

// TestPhase06PerServiceFailureIsolationAndAllDownError verifies:
// 1. Service 1 failing on E1 fails over to E2 while Service 2 stays healthy on E1.
// 2. Stopping all allowed exits produces a clean distinguishable failure.
func TestPhase06PerServiceFailureIsolationAndAllDownError(t *testing.T) {
	idI1, _ := crypto.GenerateIdentity()
	pubI1 := config.FormatPublicKey(idI1.PublicKey())
	idE1, _ := crypto.GenerateIdentity()
	pubE1 := config.FormatPublicKey(idE1.PublicKey())
	idE2, _ := crypto.GenerateIdentity()
	pubE2 := config.FormatPublicKey(idE2.PublicKey())

	e1Listen := freePort(t)
	e2Listen := freePort(t)
	svc1Port := startTaggedTCPEcho(t, "e2-svc1:")
	svc2Port := freePort(t)

	// Bind svc2 on 127.0.0.2 (E1's TargetHost); leave svc1 unbound on 127.0.0.2 so E1 refuses svc1.
	lnSvc2, err := net.Listen("tcp", fmt.Sprintf("127.0.0.2:%d", svc2Port))
	if err != nil {
		t.Skipf("loopback alias 127.0.0.2 unavailable: %v", err)
	}
	t.Cleanup(func() { _ = lnSvc2.Close() })
	go func() {
		for {
			c, err := lnSvc2.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				b := make([]byte, 128)
				n, err := conn.Read(b)
				if err != nil && !errors.Is(err, io.EOF) {
					return
				}
				_, _ = fmt.Fprintf(conn, "e1-svc2:%s", string(b[:n]))
			}(c)
		}
	}()

	makeExit := func(id string, ident *crypto.Identity, listenPort uint16, targetHost string) *Node {
		toml := fmt.Sprintf(`
schema_version = 2
[node]
id = %q
role = "hybrid"
identity_key_file = "unused"
[[transport_listen]]
transport = "tcp"
port = %d
[panel_integration]
target_host = %q
preserve_client_ip = "none"
[[peers]]
id = "i1"
public_key = %q
weight = 10
[[tunnels]]
id = "tun-svc"
name = "svc-iso"
mode = "relay"
[[tunnels.members]]
peer_id = "i1"
role = "entry"
weight = 10
[[tunnels.services]]
id = "s1"
kind = "port"
port = %d
target_port = %d
protocols = ["tcp"]
[[tunnels.services]]
id = "s2"
kind = "port"
port = %d
target_port = %d
protocols = ["tcp"]
`, id, listenPort, targetHost, pubI1, freePort(t), svc1Port, freePort(t), svc2Port)
		cfg := parseNodeCfg(t, toml)
		n, err := New(cfg, ident, Options{})
		if err != nil {
			t.Fatalf("new %s: %v", id, err)
		}
		if err := n.Start(); err != nil {
			t.Fatalf("start %s: %v", id, err)
		}
		return n
	}

	nE1 := makeExit("e1", idE1, e1Listen, "127.0.0.2")
	nE2 := makeExit("e2", idE2, e2Listen, "127.0.0.1")
	t.Cleanup(func() {
		_ = nE1.Stop()
		_ = nE2.Stop()
	})

	entry1 := freePort(t)
	entry2 := freePort(t)
	i1TOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "i1"
role = "hybrid"
identity_key_file = "unused"
[[peers]]
id = "e1"
public_key = %q
weight = 10
ipv4_pool = ["127.0.0.1"]
[[peers.endpoints]]
transport = "tcp"
ports = [%d]
direction = "outbound"
[[peers]]
id = "e2"
public_key = %q
weight = 10
ipv4_pool = ["127.0.0.1"]
[[peers.endpoints]]
transport = "tcp"
ports = [%d]
direction = "outbound"
[[tunnels]]
id = "tun-svc"
name = "svc-iso"
mode = "relay"
[tunnels.policy]
routing = "standby"
[[tunnels.members]]
peer_id = "e1"
role = "exit"
weight = 10
priority = 1
[[tunnels.members]]
peer_id = "e2"
role = "exit"
weight = 10
priority = 2
[[tunnels.services]]
id = "s1"
kind = "port"
port = %d
target_port = %d
protocols = ["tcp"]
[[tunnels.services]]
id = "s2"
kind = "port"
port = %d
target_port = %d
protocols = ["tcp"]
`, pubE1, e1Listen, pubE2, e2Listen, entry1, svc1Port, entry2, svc2Port)
	cfgI1 := parseNodeCfg(t, i1TOML)
	nI1, err := New(cfgI1, idI1, Options{})
	if err != nil {
		t.Fatalf("new i1: %v", err)
	}
	if err := nI1.Start(); err != nil {
		t.Fatalf("start i1: %v", err)
	}
	t.Cleanup(func() { _ = nI1.Stop() })

	// Service 1 must fail over from E1 (refused) to E2; Service 2 stays on primary E1.
	waitPhase06(t, 6*time.Second, func() bool {
		r1, err1 := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", entry1), "hi")
		r2, err2 := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", entry2), "hi")
		return err1 == nil && r1 == "e2-svc1:hi" && err2 == nil && r2 == "e1-svc2:hi"
	})

	// The fast failure check must use the exact tunnel generation and
	// must not count an exhausted standby as a replacement.
	nI1.mu.RLock()
	tr := nI1.tunnels["tun-svc"]
	mainLink, spareLink := tr.links["e1"], tr.links["e2"]
	spareQuota := tr.memberQuotas["e2"]
	nI1.mu.RUnlock()
	waitPhase06(t, 6*time.Second, func() bool {
		primary, ok := mainLink.session().(*session.MPSession)
		if !ok {
			return false
		}
		backup := nI1.standbyFor(primary)
		return backup != nil && backup == spareLink.session() && nI1.standbyFor(backup) == nil
	})
	primary := mainLink.session().(*session.MPSession)
	if spareQuota.Used() == 0 {
		t.Fatal("missing standby usage")
	}
	spareQuota.SetLimit(1)
	if nI1.standbyFor(primary) != nil {
		t.Fatal("over-quota standby selected")
	}
	spareQuota.SetLimit(0)
	// Stop all allowed exits -> distinguishable failure (no data returned).
	_ = nE1.Stop()
	_ = nE2.Stop()
	waitPhase06(t, 5*time.Second, func() bool {
		r, err := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", entry1), "down")
		return err != nil || r == ""
	})
}

// TestPhase06UDPFlowStickinessOnMemberAddition verifies that an active healthy
// UDP flow continues undisturbed when a new peer is added via Reload.
func TestPhase06UDPFlowStickinessOnMemberAddition(t *testing.T) {
	idI1, _ := crypto.GenerateIdentity()
	pubI1 := config.FormatPublicKey(idI1.PublicKey())
	idE1, _ := crypto.GenerateIdentity()
	pubE1 := config.FormatPublicKey(idE1.PublicKey())
	idE2, _ := crypto.GenerateIdentity()
	pubE2 := config.FormatPublicKey(idE2.PublicKey())

	e1Listen := freePort(t)
	e2Listen := freePort(t)
	udpEchoConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen udp echo: %v", err)
	}
	t.Cleanup(func() { _ = udpEchoConn.Close() })
	udpTargetPort := uint16(udpEchoConn.LocalAddr().(*net.UDPAddr).Port)
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := udpEchoConn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = udpEchoConn.WriteToUDP(append([]byte("echo:"), buf[:n]...), addr)
		}
	}()

	e1TOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "e1"
role = "hybrid"
identity_key_file = "unused"
[[transport_listen]]
transport = "tcp"
port = %d
[panel_integration]
target_host = "127.0.0.1"
preserve_client_ip = "none"
[[peers]]
id = "i1"
public_key = %q
weight = 10
[[tunnels]]
id = "tun-udp"
name = "udp-sticky"
mode = "relay"
[[tunnels.members]]
peer_id = "i1"
role = "entry"
weight = 10
[[tunnels.services]]
id = "u1"
kind = "port"
port = %d
target_port = %d
protocols = ["udp"]
`, e1Listen, pubI1, freePort(t), udpTargetPort)
	cfgE1 := parseNodeCfg(t, e1TOML)
	nE1, err := New(cfgE1, idE1, Options{})
	if err != nil {
		t.Fatalf("new e1: %v", err)
	}
	if err := nE1.Start(); err != nil {
		t.Fatalf("start e1: %v", err)
	}
	t.Cleanup(func() { _ = nE1.Stop() })

	entryUDP := freePort(t)
	i1TOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "i1"
role = "hybrid"
identity_key_file = "unused"
[[peers]]
id = "e1"
public_key = %q
weight = 10
ipv4_pool = ["127.0.0.1"]
[[peers.endpoints]]
transport = "tcp"
ports = [%d]
direction = "outbound"
[[tunnels]]
id = "tun-udp"
name = "udp-sticky"
mode = "relay"
[[tunnels.members]]
peer_id = "e1"
role = "exit"
weight = 10
[[tunnels.services]]
id = "u1"
kind = "port"
port = %d
target_port = %d
protocols = ["udp"]
`, pubE1, e1Listen, entryUDP, udpTargetPort)
	cfgI1 := parseNodeCfg(t, i1TOML)
	nI1, err := New(cfgI1, idI1, Options{})
	if err != nil {
		t.Fatalf("new i1: %v", err)
	}
	if err := nI1.Start(); err != nil {
		t.Fatalf("start i1: %v", err)
	}
	t.Cleanup(func() { _ = nI1.Stop() })

	client, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(entryUDP)})
	if err != nil {
		t.Fatalf("dial udp: %v", err)
	}
	defer client.Close()

	waitPhase06(t, 5*time.Second, func() bool {
		_, _ = client.Write([]byte("pkt0"))
		_ = client.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		buf := make([]byte, 128)
		n, err := client.Read(buf)
		return err == nil && bytes.Equal(buf[:n], []byte("echo:pkt0"))
	})

	// Hot-add peer E2 to the node config; active UDP flow must stay sticky and alive.
	i1NextTOML := i1TOML + fmt.Sprintf(`
[[peers]]
id = "e2"
public_key = %q
weight = 10
ipv4_pool = ["127.0.0.1"]
[[peers.endpoints]]
transport = "tcp"
ports = [%d]
direction = "outbound"
`, pubE2, e2Listen)
	cfgI1Next := parseNodeCfg(t, i1NextTOML)
	if err := nI1.Reload(cfgI1Next); err != nil {
		t.Fatalf("reload add peer: %v", err)
	}

	for i := 1; i <= 5; i++ {
		msg := fmt.Sprintf("pkt%d", i)
		if _, err := client.Write([]byte(msg)); err != nil {
			t.Fatalf("write %s: %v", msg, err)
		}
		_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 128)
		n, err := client.Read(buf)
		if err != nil || string(buf[:n]) != "echo:"+msg {
			t.Fatalf("udp flow disrupted after member add: got=%q err=%v", string(buf[:n]), err)
		}
	}
}
