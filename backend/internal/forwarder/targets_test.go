package forwarder

import (
	"fmt"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestTargetOrder(t *testing.T) {
	var h targetHealth
	targets := []string{"a:1", "b:1", "c:1"}
	first := map[string]int{}
	home := map[netip.Addr]string{}
	for i := range 3000 {
		client := netip.MustParseAddr(fmt.Sprintf("10.0.%d.%d", i/250, i%250))
		order := h.order(targets, client)
		if len(order) != 3 || h.order(targets, client)[0] != order[0] {
			t.Fatal("a user's server changed")
		}
		first[order[0]]++
		home[client] = order[0]
	}
	for target, n := range first {
		if n < 850 || n > 1150 {
			t.Errorf("%s has %d of 3000 users", target, n)
		}
	}
	h.report("a:1", false)
	for client, was := range home {
		order := h.order(targets, client)
		if order[2] != "a:1" || was != "a:1" && order[0] != was {
			t.Fatalf("home %s, order %v with a down", was, order)
		}
	}
	h.report("a:1", true)
	for client, was := range home {
		if h.order(targets, client)[0] != was {
			t.Fatal("users did not return")
		}
	}
}

func TestDialSkipsDeadTarget(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	dead, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone := dead.Addr().String()
	_ = dead.Close()
	f, err := New(Policy{TargetHost: "127.0.0.1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := f.dialTarget(t.Context(), f.policy.Load(), []string{gone, l.Addr().String()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if c.RemoteAddr().String() != l.Addr().String() || !time.Now().Before(f.health.down[gone]) {
		t.Fatalf("connected to %v, down %v", c.RemoteAddr(), f.health.down)
	}
}
