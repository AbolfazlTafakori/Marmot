package node

import (
	"context"
	"net"
	"net/netip"
	"testing"

	"marmot/internal/config"
	"marmot/internal/transport"
)

func TestProfileListenerRefreshIsolation(t *testing.T) {
	ctx := context.Background()
	tr, err := transport.Get("tcp")
	if err != nil {
		t.Fatal(err)
	}
	makeListener := func(profile string) *interListener {
		l, err := tr.Listen(ctx, transport.ListenConfig{Addr: netip.MustParseAddrPort("127.0.0.1:0")})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		return &interListener{profile: profile, l: l}
	}
	a, b := makeListener("marmot-awg@a"), makeListener("marmot-tun@b")
	n := &Node{ctx: ctx, running: true, cfg: &config.Config{}, listeners: map[string]*interListener{"a": a, "b": b}}
	if err := n.RefreshProfileListeners(a.profile, false); err != nil {
		t.Fatal(err)
	}
	if len(n.listeners) != 1 || n.listeners["b"] != b {
		t.Fatal("sibling listener changed")
	}
	if c, err := net.Dial("tcp", a.addr()); err == nil {
		c.Close()
		t.Fatal("old listener still bound")
	}
	c, err := net.Dial("tcp", b.addr())
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}
