package node

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

func buildDNSQuery(qname string) []byte {
	pkt := []byte{
		0x12, 0x34, // ID
		0x01, 0x00, // RD=1
		0x00, 0x01, // QDCOUNT=1
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	for _, label := range splitDots(qname) {
		pkt = append(pkt, byte(len(label)))
		pkt = append(pkt, label...)
	}
	pkt = append(pkt, 0x00, 0x00, 0x01, 0x00, 0x01) // QTYPE=A, QCLASS=IN
	return pkt
}

func splitDots(s string) []string {
	var out []string
	cur := ""
	for i := 0; i < len(s); i++ {
		if s[i] == '.' {
			if cur != "" {
				out = append(out, cur)
				cur = ""
			}
		} else {
			cur += string(s[i])
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

// startMockTCPDNS starts an RFC 1035 TCP DNS responder answering every query
// with a 4-byte IPv4 marker payload so we can tell which upstream resolved it.
func startMockTCPDNS(t *testing.T, marker [4]byte) uint16 {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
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
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				var hdr [2]byte
				if _, err := io.ReadFull(conn, hdr[:]); err != nil {
					return
				}
				n := int(binary.BigEndian.Uint16(hdr[:]))
				q := make([]byte, n)
				if _, err := io.ReadFull(conn, q); err != nil {
					return
				}
				resp := append([]byte(nil), q[:2]...)
				resp = append(resp, marker[:]...)
				out := make([]byte, 2+len(resp))
				binary.BigEndian.PutUint16(out[:2], uint16(len(resp)))
				copy(out[2:], resp)
				_, _ = conn.Write(out)
			}(c)
		}
	}()
	return uint16(l.Addr().(*net.TCPAddr).Port)
}

func startMockUDPDNS(t *testing.T, marker [4]byte) uint16 {
	t.Helper()
	uc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = uc.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := uc.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if n < 2 {
				continue
			}
			resp := append([]byte(nil), buf[:2]...)
			resp = append(resp, marker[:]...)
			_, _ = uc.WriteToUDP(resp, from)
		}
	}()
	return uint16(uc.LocalAddr().(*net.UDPAddr).Port)
}

func TestSplitDNSAntiLeakAndDirectDomains(t *testing.T) {
	tunnelDNS := startMockTCPDNS(t, [4]byte{8, 8, 8, 8})
	directDNS := startMockUDPDNS(t, [4]byte{10, 20, 30, 40})
	directEcho := echoServer(t)

	iranID, _ := crypto.GenerateIdentity()
	kharejID, _ := crypto.GenerateIdentity()
	inter, socksPort := freePort(t), freePort(t)

	// Pick a free local UDP port for SplitDNSListen.
	uTmp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	dnsPort := uint16(uTmp.LocalAddr().(*net.UDPAddr).Port)
	_ = uTmp.Close()

	// Note: kharej has role = "exit" and AllowDestination allowing loopback,
	// except we verify direct bypass works EVEN when kharej is role = "relay"
	// for direct destinations, or here kharej is "exit" for tunneled DNS.
	kharejTOML := fmt.Sprintf(`
[node]
id = "kharej-dns"
role = "exit"
identity_key_file = "unused"
[[transport_listen]]
transport = "tls"
port = %d
[[peers]]
id = "iran-dns"
public_key = %q
[api]
listen = "127.0.0.1:%d"
`, inter, config.FormatPublicKey(iranID.PublicKey()), freePort(t))

	iranTOML := fmt.Sprintf(`
[node]
id = "iran-dns"
identity_key_file = "unused"
[socks5]
enabled = true
listen = "127.0.0.1:%d"
split_dns_listen = "127.0.0.1:%d"
dns_upstream = "127.0.0.1:%d"
direct_dns_upstream = "127.0.0.1:%d"
direct_domains = ["ir", "shaparak.ir"]
direct_cidrs = ["127.0.0.1/32"]
[[peers]]
id = "kharej-dns"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tls"
  ports = [%d]
[api]
listen = "127.0.0.1:%d"
`, socksPort, dnsPort, tunnelDNS, directDNS, config.FormatPublicKey(kharejID.PublicKey()), inter, freePort(t))

	// On kharej, do NOT set exitDestinations override for general loopback?
	// Wait: tunnelDNS runs on 127.0.0.1:tunnelDNS, so allow tunnelDNS IP on kharej!
	kharej, err := New(parse(t, kharejTOML), kharejID, Options{
		exitDestinations: func(ip netip.Addr) bool { return ip.IsLoopback() },
	})
	if err != nil {
		t.Fatal(err)
	}
	iran, err := New(parse(t, iranTOML), iranID, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := kharej.Start(); err != nil {
		t.Fatal(err)
	}
	if err := iran.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = iran.Stop()
		_ = kharej.Stop()
	})
	(&relayFixture{t: t}).waitPeerUp(iran, "kharej-dns")

	// 1. Foreign domain -> must resolve over the encrypted tunnel TCP stream (8.8.8.8 marker).
	dnsClient, err := net.Dial("udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(dnsPort))))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dnsClient.Close() }()
	_ = dnsClient.SetDeadline(time.Now().Add(5 * time.Second))

	if _, err := dnsClient.Write(buildDNSQuery("github.com")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 128)
	n, err := dnsClient.Read(buf)
	if err != nil || n != 6 || buf[2] != 8 || buf[5] != 8 {
		t.Fatalf("foreign DNS query did not traverse exit tunnel: got %v err=%v", buf[:n], err)
	}

	// 2. Domestic .ir domain -> must resolve via direct domestic DNS upstream (10.20.30.40 marker).
	if _, err := dnsClient.Write(buildDNSQuery("bank.shaparak.ir")); err != nil {
		t.Fatal(err)
	}
	n, err = dnsClient.Read(buf)
	if err != nil || n != 6 || buf[2] != 10 || buf[5] != 40 {
		t.Fatalf("domestic .ir DNS query did not route direct: got %v err=%v", buf[:n], err)
	}

	// 3. Stop kharej completely and verify direct CIDR SOCKS5 traffic STILL succeeds locally!
	_ = kharej.Stop()
	socksAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(socksPort)))
	c, rep, _ := socksRequest(t, socksAddr, 1, "127.0.0.1", directEcho)
	if rep != 0 {
		t.Fatalf("direct CIDR SOCKS5 failed when remote exit was down: rep=%d", rep)
	}
	_, _ = c.Write([]byte("local-direct"))
	got := make([]byte, 12)
	if _, err := io.ReadFull(c, got); err != nil || string(got) != "local-direct" {
		t.Fatalf("direct CIDR echo = %q err=%v", got, err)
	}
	_ = c.Close()
}

func TestPeerAndPortQuotaEnforcement(t *testing.T) {
	iranID, _ := crypto.GenerateIdentity()
	kharejID, _ := crypto.GenerateIdentity()
	inter, userPort, targetPort := freePort(t), freePort(t), echoServer(t)

	kharejTOML := fmt.Sprintf(`
[node]
id = "kharej-q"
role = "relay"
identity_key_file = "unused"
[[transport_listen]]
transport = "tls"
port = %d
[[peers]]
id = "iran-q"
public_key = %q
[api]
listen = "127.0.0.1:%d"
`, inter, config.FormatPublicKey(iranID.PublicKey()), freePort(t))

	iranTOML := fmt.Sprintf(`
[node]
id = "iran-q"
role = "relay"
identity_key_file = "unused"
[steering]
tunneled_ports = [%d]
[steering.port_map]
%d = %d
[steering.port_quota]
%d = "2KiB"
[[peers]]
id = "kharej-q"
public_key = %q
quota = "8KiB"
rate_bps = "512KiB"
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tls"
  ports = [%d]
[api]
listen = "127.0.0.1:%d"
`, userPort, userPort, targetPort, userPort, config.FormatPublicKey(kharejID.PublicKey()), inter, freePort(t))

	kharej, err := New(parse(t, kharejTOML), kharejID, Options{})
	if err != nil {
		t.Fatal(err)
	}
	iran, err := New(parse(t, iranTOML), iranID, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := kharej.Start(); err != nil {
		t.Fatal(err)
	}
	if err := iran.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = iran.Stop()
		_ = kharej.Stop()
	})
	(&relayFixture{t: t}).waitPeerUp(iran, "kharej-q")

	// Send 1500 bytes (echoes 1500 back -> 3000 bytes >= 2KiB port quota).
	c1, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(userPort))))
	if err != nil {
		t.Fatal(err)
	}
	_ = c1.SetDeadline(time.Now().Add(4 * time.Second))
	_, _ = c1.Write(make([]byte, 1500))
	_, _ = io.ReadAll(c1)
	_ = c1.Close()

	st := iran.Snapshot()
	if len(st.Ports) != 1 || !st.Ports[0].QuotaExceeded {
		t.Fatalf("expected port quota exceeded in snapshot, got %+v", st.Ports)
	}

	// Subsequent connection on the quota-exhausted port must be closed immediately.
	c2, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(userPort))))
	if err == nil {
		_ = c2.SetDeadline(time.Now().Add(2 * time.Second))
		if n, rerr := c2.Read(make([]byte, 16)); rerr == nil && n > 0 {
			t.Fatalf("expected connection on quota-exceeded port to close, read %d bytes", n)
		}
		_ = c2.Close()
	}
}
