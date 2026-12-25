package rawip

import (
	"bytes"
	"context"
	"net/netip"
	"os"
	"testing"
	"time"

	"marmot/internal/transport"
)

// Raw sockets need CAP_NET_RAW, so this runs only where it is asked for.
func TestRawCarriers(t *testing.T) {
	if os.Getenv("MARMOT_TEST_RAW") != "1" {
		t.Skip("set MARMOT_TEST_RAW=1 with CAP_NET_RAW")
	}
	for _, name := range Names() {
		for _, addr := range []string{"127.0.0.1:18443", "[::1]:18443"} {
			t.Run(name+"/"+addr, func(t *testing.T) { exchange(t, name, netip.MustParseAddrPort(addr)) })
		}
	}
}

func exchange(t *testing.T, name string, addr netip.AddrPort) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tr, err := transport.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	opts := map[string]any{"mask": "secret"}
	l, err := tr.Listen(ctx, transport.ListenConfig{Addr: netip.AddrPortFrom(netip.IPv6Unspecified(), addr.Port()), Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	// Two clients of one address must not see each other's packets.
	for i := range 2 {
		c, err := tr.Dial(ctx, transport.Endpoint{Addr: addr, Options: opts}, netip.Addr{})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		hello := []byte{'h', byte(i)}
		if _, err := c.Write(hello); err != nil {
			t.Fatal(err)
		}
		s, err := l.Accept()
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 64)
		if n, err := s.Read(buf); err != nil || !bytes.Equal(buf[:n], hello) {
			t.Fatalf("%q, %v", buf[:n], err)
		}
		if _, err := s.Write(hello); err != nil {
			t.Fatal(err)
		}
		if n, err := c.Read(buf); err != nil || !bytes.Equal(buf[:n], hello) {
			t.Fatalf("%q, %v", buf[:n], err)
		}
		cd, sd := c.(transport.Datagrammer), s.(transport.Datagrammer)
		for _, dir := range [][2]transport.Datagrammer{{cd, sd}, {sd, cd}} {
			for k := range 200 {
				msg := bytes.Repeat([]byte{byte(k), byte(i)}, dir[0].MaxDatagramSize()/2)
				if err := dir[0].SendDatagram(msg); err != nil {
					t.Fatal(err)
				}
				got, err := dir[1].ReceiveDatagram(ctx)
				if err != nil || !bytes.Equal(got, msg) {
					t.Fatalf("datagram %d: %d bytes, %v", k, len(got), err)
				}
			}
		}
	}
}

// TestFakeTCPDecoySNI runs faketcp with a decoy ClientHello and checks data
// flows both ways; the hello format is covered by the unit tests.
func TestFakeTCPDecoySNI(t *testing.T) {
	if os.Getenv("MARMOT_TEST_RAW") != "1" {
		t.Skip("set MARMOT_TEST_RAW=1 with CAP_NET_RAW")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tr, err := transport.Get(FakeTCP)
	if err != nil {
		t.Fatal(err)
	}
	opts := map[string]any{"mask": "secret", "decoy_sni": "www.wikipedia.org"}
	addr := netip.MustParseAddrPort("127.0.0.1:18444")
	l, err := tr.Listen(ctx, transport.ListenConfig{Addr: addr, Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	c, err := tr.Dial(ctx, transport.Endpoint{Addr: addr, Options: opts}, netip.Addr{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := c.Write([]byte("after the hello")); err != nil {
		t.Fatal(err)
	}
	s, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	buf := make([]byte, 64)
	n, err := s.Read(buf)
	if err != nil || string(buf[:n]) != "after the hello" {
		t.Fatalf("%q %v", buf[:n], err)
	}
	if _, err := s.Write([]byte("reply")); err != nil {
		t.Fatal(err)
	}
	if n, err := c.Read(buf); err != nil || string(buf[:n]) != "reply" {
		t.Fatalf("%q %v", buf[:n], err)
	}
}

func TestFakeTCPDesync(t *testing.T) {
	if os.Getenv("MARMOT_TEST_RAW") != "1" {
		t.Skip("set MARMOT_TEST_RAW=1 with CAP_NET_RAW")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tr, err := transport.Get(FakeTCP)
	if err != nil {
		t.Fatal(err)
	}
	// The client injects a low-TTL decoy at connection start; the server must
	// drop it and the real stream must arrive intact, even over loopback where
	// the decoy does not expire.
	opts := map[string]any{"mask": "secret"}
	addr := netip.MustParseAddrPort("127.0.0.1:18446")
	l, err := tr.Listen(ctx, transport.ListenConfig{Addr: addr, Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	dialOpts := map[string]any{"mask": "secret", "desync": "fake-ttl=3"}
	c, err := tr.Dial(ctx, transport.Endpoint{Addr: addr, Options: dialOpts}, netip.Addr{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	want := bytes.Repeat([]byte("payload-not-decoy;"), 50)
	if _, err := c.Write(want); err != nil {
		t.Fatal(err)
	}
	s, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	got := make([]byte, len(want))
	read := 0
	for read < len(want) {
		n, err := s.Read(got[read:])
		if err != nil {
			t.Fatalf("read after %d bytes: %v", read, err)
		}
		read += n
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("stream corrupted by the decoy: got %q", got[:32])
	}
}
