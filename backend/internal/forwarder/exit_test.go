package forwarder

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"marmot/internal/core"
	"marmot/internal/frame"
)

func TestExitAllowed(t *testing.T) {
	allowed := []string{"1.1.1.1", "198.51.100.7", "2606:4700::1111", "2001:4860::8888"}
	refused := []string{
		"127.0.0.1", "127.8.9.10", "::1", "::ffff:127.0.0.1", // this host
		"10.0.0.1", "172.16.5.4", "192.168.1.1", "fd00::1", // private
		"169.254.1.1", "fe80::1", // link-local
		"100.64.0.1", "100.127.255.254", // CGNAT
		"0.0.0.0", "0.1.2.3", "::", // unspecified / this network
		"224.0.0.1", "239.1.1.1", "ff02::1", "255.255.255.255", // multicast, broadcast
	}
	for _, s := range allowed {
		if !exitAllowed(netip.MustParseAddr(s)) {
			t.Errorf("%s refused", s)
		}
	}
	for _, s := range refused {
		if exitAllowed(netip.MustParseAddr(s)) {
			t.Errorf("%s allowed", s)
		}
	}
	if !isLocalAddr(netip.MustParseAddr("127.0.0.1")) {
		t.Fatal("loopback not seen as local")
	}
	if exitDestinationAllowed(netip.MustParseAddr("127.0.0.1")) {
		t.Fatal("production rule allows loopback")
	}
}

func exitHeader(proto core.Proto, d frame.Destination) frame.StreamHeader {
	return frame.StreamHeader{Proto: proto, Class: core.ClassTunneled, TargetPort: d.Port, Client: client, Dest: d}
}

func echoTCP(t *testing.T) uint16 {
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
			go func() {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}()
		}
	}()
	return uint16(l.Addr().(*net.TCPAddr).Port)
}

// stubDNSAction describes how stubDNSResolver answers a query for a host.
type stubDNSAction struct {
	ip    [4]byte
	hasIP bool
	rcode byte // 0 = NOERROR, 3 = NXDOMAIN
	delay time.Duration
	hang  bool
}

// stubDNSResolver runs an isolated in-process UDP DNS server on loopback and
// returns a pure-Go *net.Resolver wired exclusively to it, so unit tests never
// depend on the host OS or external DNS servers.
func stubDNSResolver(t *testing.T, table map[string]stubDNSAction) *net.Resolver {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() {
		close(done)
		_ = pc.Close()
	})
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			req := append([]byte(nil), buf[:n]...)
			go handleStubDNS(pc, addr, req, table, done)
		}
	}()
	srvAddr := pc.LocalAddr().String()
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "udp", srvAddr)
		},
	}
}

func handleStubDNS(pc net.PacketConn, addr net.Addr, req []byte, table map[string]stubDNSAction, done <-chan struct{}) {
	if len(req) < 12 {
		return
	}
	name, qtype, qEnd, ok := parseDNSQuestion(req)
	if !ok {
		return
	}
	act, found := table[strings.ToLower(name)]
	if !found {
		act = stubDNSAction{rcode: 3} // NXDOMAIN
	}
	if act.hang {
		<-done
		return
	}
	if act.delay > 0 {
		select {
		case <-time.After(act.delay):
		case <-done:
			return
		}
	}
	resp := buildDNSReply(req[:qEnd], qtype, act)
	_, _ = pc.WriteTo(resp, addr)
}

func parseDNSQuestion(pkt []byte) (string, uint16, int, bool) {
	i := 12
	var labels []string
	for i < len(pkt) {
		l := int(pkt[i])
		i++
		if l == 0 {
			break
		}
		if i+l > len(pkt) {
			return "", 0, 0, false
		}
		labels = append(labels, string(pkt[i:i+l]))
		i += l
	}
	if i+4 > len(pkt) {
		return "", 0, 0, false
	}
	qtype := binary.BigEndian.Uint16(pkt[i : i+2])
	return strings.Join(labels, "."), qtype, i + 4, true
}

func buildDNSReply(headerAndQuestion []byte, qtype uint16, act stubDNSAction) []byte {
	resp := make([]byte, len(headerAndQuestion))
	copy(resp, headerAndQuestion)
	// QR=1, RD copied, RA=1, RCODE=act.rcode
	resp[2] = 0x81
	resp[3] = 0x80 | (act.rcode & 0x0f)
	binary.BigEndian.PutUint16(resp[6:8], 0)   // ANCOUNT
	binary.BigEndian.PutUint16(resp[8:10], 0)  // NSCOUNT
	binary.BigEndian.PutUint16(resp[10:12], 0) // ARCOUNT
	if act.rcode == 0 && act.hasIP && qtype == 1 {
		binary.BigEndian.PutUint16(resp[6:8], 1)
		// Pointer to question name at offset 12, TYPE=A, CLASS=IN, TTL=60, RDLENGTH=4
		resp = append(resp, 0xc0, 0x0c, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x00, 0x3c, 0x00, 0x04)
		resp = append(resp, act.ip[:]...)
	}
	return resp
}

func TestExitRefusals(t *testing.T) {
	port := echoTCP(t)
	noExit := newForwarder(t, Policy{})
	if r := reply(t, serve(t, noExit, exitHeader(core.ProtoTCP, frame.Destination{IP: netip.MustParseAddr("1.1.1.1"), Port: 443}))); r != frame.ReplyDenied {
		t.Fatalf("exit without permission: reply %d", r)
	}
	res := stubDNSResolver(t, map[string]stubDNSAction{
		"localhost":            {ip: [4]byte{127, 0, 0, 1}, hasIP: true},
		"no-such-host.invalid": {rcode: 3},
		"slow-local.invalid":   {ip: [4]byte{127, 0, 0, 1}, hasIP: true, delay: 40 * time.Millisecond},
		"hang.invalid":         {hang: true},
	})
	f := newForwarder(t, Policy{AllowExit: true, Resolver: res, DialTimeout: 1 * time.Second})
	for _, d := range []frame.Destination{
		{IP: netip.MustParseAddr("127.0.0.1"), Port: port}, // the exit server itself
		{IP: netip.MustParseAddr("10.1.2.3"), Port: 80},    // its internal network
		{Host: "localhost", Port: port},                    // the same, through DNS
		{Host: "slow-local.invalid", Port: port},           // slow DNS resolving to loopback
	} {
		if r := reply(t, serve(t, f, exitHeader(core.ProtoTCP, d))); r != frame.ReplyDenied {
			t.Errorf("%+v: reply %d, want denied", d, r)
		}
	}
	if r := reply(t, serve(t, f, exitHeader(core.ProtoTCP, frame.Destination{Host: "no-such-host.invalid", Port: 80}))); r != frame.ReplyUnreachable {
		t.Fatalf("unresolvable name (NXDOMAIN): reply %d, want unreachable", r)
	}
	fShort := newForwarder(t, Policy{AllowExit: true, Resolver: res, DialTimeout: 150 * time.Millisecond})
	if r := reply(t, serve(t, fShort, exitHeader(core.ProtoTCP, frame.Destination{Host: "hang.invalid", Port: 80}))); r != frame.ReplyUnreachable {
		t.Fatalf("DNS timeout: reply %d, want unreachable", r)
	}

	// Cancellation during DNS lookup must terminate Serve promptly without hanging.
	ctx, cancel := context.WithCancel(context.Background())
	peer, local := net.Pipe()
	t.Cleanup(func() { _ = peer.Close() })
	_ = peer.SetDeadline(time.Now().Add(2 * time.Second))
	served := make(chan struct{})
	go func() {
		defer close(served)
		f.Serve(ctx, local, exitHeader(core.ProtoTCP, frame.Destination{Host: "hang.invalid", Port: 80}))
	}()
	time.AfterFunc(40*time.Millisecond, cancel)
	if r := reply(t, peer); r != frame.ReplyUnreachable {
		t.Fatalf("cancelled DNS: reply %d, want unreachable", r)
	}
	select {
	case <-served:
	case <-time.After(1 * time.Second):
		t.Fatal("Serve did not return after context cancellation")
	}
}

func TestExitRealResolverIntegration(t *testing.T) {
	// Verifies the production OS resolver path offline using localhost.
	port := echoTCP(t)
	f := newForwarder(t, Policy{AllowExit: true})
	if r := reply(t, serve(t, f, exitHeader(core.ProtoTCP, frame.Destination{Host: "localhost", Port: port}))); r != frame.ReplyDenied {
		t.Fatalf("real resolver localhost: reply %d, want denied", r)
	}
}

func TestExitDelivers(t *testing.T) {
	f := newForwarder(t, Policy{AllowExit: true, AllowUDP: true, UDPIdleTimeout: 300 * time.Millisecond,
		AllowDestination: func(netip.Addr) bool { return true }}) // everything here is loopback

	port := echoTCP(t)
	for _, d := range []frame.Destination{
		{IP: netip.MustParseAddr("127.0.0.1"), Port: port},
		{Host: "localhost", Port: port}, // resolved on the exit node
	} {
		c := serve(t, f, exitHeader(core.ProtoTCP, d))
		if r := reply(t, c); r != frame.ReplyOK {
			t.Fatalf("%+v: reply %d", d, r)
		}
		_, _ = c.Write([]byte("hello"))
		got := make([]byte, 5)
		if _, err := io.ReadFull(c, got); err != nil || string(got) != "hello" {
			t.Fatalf("%+v: echo %q %v", d, got, err)
		}
	}

	uc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer uc.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := uc.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = uc.WriteToUDP(buf[:n], from)
		}
	}()
	d := frame.Destination{IP: netip.MustParseAddr("127.0.0.1"), Port: uint16(uc.LocalAddr().(*net.UDPAddr).Port)}
	c := serve(t, f, exitHeader(core.ProtoUDP, d))
	if r := reply(t, c); r != frame.ReplyOK {
		t.Fatalf("udp reply %d", r)
	}
	scratch := make([]byte, 2+frame.MaxDatagram)
	buf := make([]byte, frame.MaxDatagram)
	_ = frame.WriteDatagram(c, scratch, []byte("dns?"))
	if n, err := frame.ReadDatagram(c, buf); err != nil || string(buf[:n]) != "dns?" {
		t.Fatalf("udp echo %q %v", buf[:n], err)
	}
}
