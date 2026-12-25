package kcp

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/transport"
)

func TestKCPShutdown(t *testing.T) {
	tr := Transport{}
	addr := netip.MustParseAddrPort("127.0.0.1:0")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := tr.Dial(ctx, transport.Endpoint{}, netip.Addr{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := tr.Listen(t.Context(), transport.ListenConfig{Addr: addr, Options: map[string]any{"kcp_fec": "false"}}); err == nil {
		t.Fatal("non-boolean FEC")
	}
	if _, err := tr.Dial(t.Context(), transport.Endpoint{Addr: netip.MustParseAddrPort("127.0.0.1:443")}, netip.IPv6Loopback()); err == nil {
		t.Fatal("wrong family")
	}
	l, err := tr.Listen(t.Context(), transport.ListenConfig{Addr: addr})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, e := l.Accept(); done <- e }()
	if err = l.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-done:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("accept blocked")
	}
	if err = l.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestKCPObfuscated(t *testing.T) {
	tr := Transport{}
	opts := map[string]any{"kcp_obfs": "shared"}
	l, err := tr.Listen(t.Context(), transport.ListenConfig{Addr: netip.MustParseAddrPort("127.0.0.1:0"), Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	addr := netip.MustParseAddrPort(l.Addr().String())
	done := make(chan transport.Conn, 1)
	go func() { c, _ := l.Accept(); done <- c }()
	c, err := tr.Dial(t.Context(), transport.Endpoint{Addr: addr, Options: opts}, netip.Addr{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := c.Write([]byte("hidden")); err != nil {
		t.Fatal(err)
	}
	s := <-done
	if s == nil {
		t.Fatal("no connection")
	}
	defer func() { _ = s.Close() }()
	buf := make([]byte, 16)
	_ = s.(interface{ SetReadDeadline(time.Time) error }).SetReadDeadline(time.Now().Add(3 * time.Second))
	n, err := s.Read(buf)
	if err != nil || string(buf[:n]) != "hidden" {
		t.Fatalf("%q %v", buf[:n], err)
	}
}
