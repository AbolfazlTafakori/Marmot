package tun

import (
	"net/netip"
	"testing"
)

func TestKernelTable(t *testing.T) {
	for mode, k := range kernelModes {
		if _, ok := kernelOverhead[mode]; !ok {
			t.Errorf("%s: no overhead", mode)
		}
		if k.maxKey > 0 && k.minKey > 0 {
			for _, n := range []int{0, 1, 1022, 1023, 1 << 20} {
				if id := KernelID(mode, n); id < k.minKey || id > k.maxKey {
					t.Errorf("%s: link %d gets identifier %d", mode, n, id)
				}
			}
		}
		if KernelClash(mode, mode) {
			t.Errorf("%s clashes with itself", mode)
		}
	}
	for _, tc := range []struct {
		a, b string
		want bool
	}{{"sit", "6to4-gre", true}, {"6to4-ipip", "6to4-gre", true}, {"isatap", "6to4", true}, {"ipip", "fou-ipip", true}, {"sit", "6to4", false}, {"gre", "ipip", false}, {"xgre", "ipsec", false}} {
		if KernelClash(tc.a, tc.b) != tc.want || KernelClash(tc.b, tc.a) != tc.want {
			t.Errorf("%s and %s: clash is not %t", tc.a, tc.b, tc.want)
		}
	}
}

func TestSixToFour(t *testing.T) {
	src, dst := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
	l := Link{Mode: "6to4", Name: "mtk", Src: src, Dst: dst, Local: SixToFour(src), Peer: SixToFour(dst), MTU: 1400}
	if l.Local.String() != "2002:c000:201::1" {
		t.Fatal(l.Local)
	}
	if err := l.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Link){
		"other address": func(l *Link) { l.Peer = netip.MustParseAddr("2002:c000:203::1") },
		"private pair":  func(l *Link) { l.Local, l.Peer = netip.MustParseAddr("fd44::1"), netip.MustParseAddr("fd44::2") },
		"over IPv6":     func(l *Link) { l.Src = netip.MustParseAddr("2001:db8::1") },
		"itself":        func(l *Link) { l.Dst = l.Src },
		"small MTU":     func(l *Link) { l.MTU = 1200 },
		"name":          func(l *Link) { l.Name = "a/b" },
	} {
		bad := l
		change(&bad)
		if bad.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestLowerPair(t *testing.T) {
	src, dst := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
	seen := map[netip.Addr]bool{}
	for key := uint32(1); key <= 14336; key++ {
		a, b := lowerPair(key, src, dst)
		c, d := lowerPair(key, dst, src)
		if a != d || b != c || a == b {
			t.Fatalf("key %d: %v-%v and %v-%v", key, a, b, c, d)
		}
		if x := a.As4()[2]; x < 16 || x > 127 || seen[a] || seen[b] {
			t.Fatalf("key %d: %v is taken or out of range", key, a)
		}
		seen[a], seen[b] = true, true
	}
}
