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
