package tun

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/vishvananda/netlink"
)

func TestKernelModes(t *testing.T) {
	v4, w4 := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
	v6, w6 := netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("2001:db8::2")
	x, y := netip.MustParseAddr("fd44::1"), netip.MustParseAddr("fd44::2")
	for _, m := range []string{"ipip", "sit", "gre", "ip6gre", "unknown"} {
		if _, err := kernelLink(m, "mtk", v4, w6, a, b, 1400); err == nil {
			t.Fatal(m)
		}
	}
	for _, tc := range []struct {
		mode           string
		src, dst, l, r netip.Addr
	}{{"ipip", v4, w4, a, b}, {"gre", v4, w4, a, b}, {"sit", v4, w4, x, y}, {"ip6gre", v6, w6, x, y}} {
		t.Run(tc.mode, func(t *testing.T) {
			const name = "mtk"
			link, err := kernelLink(tc.mode, name, tc.src, tc.dst, tc.l, tc.r, 1400)
			if err != nil || link.Type() != tc.mode {
				t.Fatal(err)
			}
			if os.Getenv("MARMOT_TEST_TUN") != "1" {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- Kernel(ctx, tc.mode, name, tc.src, tc.dst, tc.l, tc.r, 1400) }()
			for {
				select {
				case err := <-done:
					t.Fatalf("link failed: %v", err)
				case <-time.After(10 * time.Millisecond):
				}
				dev, err := net.InterfaceByName(name)
				if err != nil || dev.Flags&net.FlagUp == 0 {
					continue
				}
				routes, err := netlink.RouteGet(tc.r.AsSlice())
				if err != nil || len(routes) == 0 || routes[0].LinkIndex != dev.Index {
					continue
				}
				if err := Kernel(ctx, tc.mode, name, tc.src, tc.dst, tc.l, tc.r, 1400); err == nil {
					t.Fatal("duplicate")
				}
				if _, err := net.InterfaceByName(name); err != nil {
					t.Fatal(err)
				}
				cancel()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if _, err := net.InterfaceByName(name); err == nil {
					t.Fatal("interface retained")
				}
				break
			}
		})
	}
}

func TestEncapsulationPlan(t *testing.T) {
	for _, mode := range []string{"fou-gre", "gue-ipip"} {
		for _, bad := range []int{-1, 0, 1023, 65536} {
			if _, _, err := encapPlan(mode, bad); err == nil {
				t.Fatal(mode, bad)
			}
		}
		base, f, err := encapPlan(mode, 41001)
		if err != nil || f.Port != 41001 {
			t.Fatal(err)
		}
		if mode == "fou-gre" && (base != "gre" || f.Protocol != 47 || f.EncapType != netlink.FOU_ENCAP_DIRECT) {
			t.Fatal(mode)
		}
		if mode == "gue-ipip" && (base != "ipip" || f.Protocol != 0 || f.EncapType != netlink.FOU_ENCAP_GUE) {
			t.Fatal(mode)
		}
	}
	if _, _, err := encapPlan("gre", 41000); err == nil {
		t.Fatal("port without encapsulation")
	}
}

func TestKeyedGREBounds(t *testing.T) {
	src, dst := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		mode  string
		port  int
		key   uint32
		valid bool
	}{
		{"gre", 0, 1, false}, {"xgre", 0, 0, false}, {"xgre", 1234, 1, false}, {"xgre", 0, 0xffffffff, true},
	} {
		err := KernelKeyed(ctx, tc.mode, "mtgre", src, dst, a, b, 1400, tc.port, tc.key)
		if err == nil || errors.Is(err, context.Canceled) != tc.valid {
			t.Fatal(tc, err)
		}
	}
}
