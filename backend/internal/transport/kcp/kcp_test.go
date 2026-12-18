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
