package steering

import (
	"net/netip"
	"testing"
)

func TestClientLimit(t *testing.T) {
	var c clientLimit
	a, b := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("::ffff:192.0.2.1")
	x, y := netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("2001:db8::2:3")
	if !c.acquire(a) || !c.acquire(b) {
		t.Fatal("refused without a limit")
	}
	c.limit.Store(2) // set while two are open
	if c.acquire(a) {
		t.Fatal("over the limit")
	}
	c.release(b)
	if !c.acquire(a) {
		t.Fatal("refused under the limit")
	}
	if !c.acquire(x) || !c.acquire(y) || c.acquire(x) {
		t.Fatal("a /64 is one user")
	}
	for _, addr := range []netip.Addr{a, a, x, y} {
		c.release(addr)
	}
	if len(c.open) != 0 {
		t.Fatalf("still open: %v", c.open)
	}
}
