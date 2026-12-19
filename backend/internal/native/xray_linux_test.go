//go:build linux && xray

package native

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"marmot/internal/carrier"
	"marmot/internal/testcert"
	"marmot/internal/transport"
	"marmot/internal/transport/tcp"
)

func client() carrier.Profile {
	return carrier.Profile{Mode: "xhttp", Role: "client", Listen: netip.MustParseAddrPort("127.0.0.1:19000"), Remote: netip.MustParseAddrPort("192.0.2.1:443"), ID: "fd54693b-b5a3-4ba1-813e-17664205d950", Path: "/marmot", ServerName: "example.com"}
}
func TestEmbeddedCarrierWire(t *testing.T) {
	for _, mode := range []string{"xhttp", "vision"} {
		t.Run(mode, func(t *testing.T) { exercise(t, mode) })
	}
}
func exercise(t *testing.T, mode string) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	l, err := (tcp.Transport{}).Listen(ctx, transport.ListenConfig{Addr: netip.MustParseAddrPort("[::]:0"), Options: map[string]any{"loopback_only": true}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	local := netip.MustParseAddrPort(l.Addr().String())
	if !local.Addr().IsLoopback() {
		t.Fatal("exposed listener")
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer func() { _ = c.Close() }(); _, _ = io.Copy(c, c) }()
		}
	}()
	reserve := func() netip.AddrPort {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		return netip.MustParseAddrPort(ln.Addr().String())
	}
	opts, _ := testcert.Loopback(t)
	c := client()
	c.Mode = mode
	if mode == "vision" {
		c.Path = ""
	}
	c.Listen = reserve()
	c.Remote = reserve()
	c.CAFile = opts["cert_file"].(string)
	s := carrier.Profile{Role: "server", Mode: mode, Listen: c.Remote, Local: local, ID: c.ID, ServerName: c.ServerName, Path: c.Path, CertFile: c.CAFile, KeyFile: opts["key_file"].(string)}
	bad := c
	bad.Listen = reserve()
	bad.ID = "2093593f-dafc-47ca-99e9-95edc6762a36"

	for _, p := range []carrier.Profile{s, c, bad} {
		e, err := openCarrier(p)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.Close() })
	}
	dial := func(addr netip.AddrPort) net.Conn {
		t.Helper()
		var d net.Dialer
		for ctx.Err() == nil {
			conn, err := d.DialContext(ctx, "tcp", addr.String())
			if err == nil {
				return conn
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatal(ctx.Err())
		return nil
	}
	_ = dial(c.Remote).Close()
	conn := dial(c.Listen)
	defer func() { _ = conn.Close() }()
	unauthorized := dial(bad.Listen)
	defer func() { _ = unauthorized.Close() }()
	_ = unauthorized.SetDeadline(time.Now().Add(4 * time.Second))
	if _, err = unauthorized.Write([]byte("reject")); err != nil {
		t.Fatal(err)
	}
	if n, err := unauthorized.Read(make([]byte, 6)); n != 0 || err == nil || os.IsTimeout(err) {
		t.Fatalf("expected rejection, received %d bytes: %v", n, err)
	}

	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	for _, size := range []int{32, 65536, 262144} {
		data := bytes.Repeat([]byte{7}, size)
		if _, err = conn.Write(data); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(data))
		if _, err = io.ReadFull(conn, got); err != nil || !bytes.Equal(got, data) {
			t.Fatal(size, err)
		}
	}
}
