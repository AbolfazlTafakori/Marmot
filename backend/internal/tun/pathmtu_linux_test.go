package tun

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
)

// TestPathMTU measures a routed path whose second hop is narrower than the
// first, with the router's ICMP errors off, as many real networks are.
func TestPathMTU(t *testing.T) {
	if os.Getenv("MARMOT_TEST_NETNS") != "1" {
		t.Skip("set MARMOT_TEST_NETNS=1 with CAP_SYS_ADMIN")
	}
	for _, narrow := range []int{1500, 1492, 1437, 1300} {
		done := make(chan error, 1)
		go func() {
			runtime.LockOSThread() // never unlocked: the thread keeps the namespace
			done <- pathMTU(narrow)
		}()
		if err := <-done; err != nil {
			t.Errorf("path of %d bytes: %v", narrow, err)
		}
	}
}

func pathMTU(narrow int) error {
	var ns [3]netns.NsHandle // client, router, server
	for i := range ns {
		h, err := netns.New() // also enters it
		if err != nil {
			return err
		}
		defer func() { _ = h.Close() }()
		ns[i] = h
	}
	veth := func(in, out int, nameA, nameB string, mtu int) error {
		if err := netns.Set(ns[in]); err != nil {
			return err
		}
		attrs := netlink.NewLinkAttrs()
		attrs.Name, attrs.MTU = nameA, mtu
		if err := netlink.LinkAdd(&netlink.Veth{LinkAttrs: attrs, PeerName: nameB, PeerMTU: uint32(mtu)}); err != nil { //nolint:gosec // small
			return err
		}
		l, err := netlink.LinkByName(nameB)
		if err != nil {
			return err
		}
		return netlink.LinkSetNsFd(l, int(ns[out]))
	}
	up := func(i int, name string, addrs ...string) error {
		return errors.Join(netns.Set(ns[i]), addressUp(name, addrs...))
	}
	via := func(i int, gw string) error {
		if err := netns.Set(ns[i]); err != nil {
			return err
		}
		return netlink.RouteAdd(&netlink.Route{Gw: netip.MustParseAddr(gw).AsSlice()})
	}
	if err := errors.Join(veth(0, 1, "c0", "r0", 1500), veth(1, 2, "r1", "s0", narrow),
		up(0, "c0", "192.0.2.1/24", "2001:db8:1::1/64"), up(1, "r0", "192.0.2.2/24", "2001:db8:1::2/64"),
		up(1, "r1", "198.51.100.2/24", "2001:db8:2::2/64"), up(2, "s0", "198.51.100.1/24", "2001:db8:2::1/64"),
		via(0, "192.0.2.2"), via(0, "2001:db8:1::2"), via(2, "198.51.100.2"), via(2, "2001:db8:2::2"),
		netns.Set(ns[1])); err != nil {
		return err
	}
	for file, v := range map[string]string{
		"/proc/sys/net/ipv4/ip_forward": "1", "/proc/sys/net/ipv6/conf/all/forwarding": "1",
		"/proc/sys/net/ipv4/icmp_ratelimit": "100000000", "/proc/sys/net/ipv4/icmp_ratemask": "2147483647",
	} {
		if err := os.WriteFile(file, []byte(v), 0); err != nil {
			return err
		}
	}
	if err := netns.Set(ns[0]); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, far := range []string{"198.51.100.1", "2001:db8:2::1"} {
		start := time.Now()
		got, err := PathMTU(ctx, netip.Addr{}, netip.MustParseAddr(far))
		if err != nil {
			return errors.Join(errors.New(far), err)
		}
		if got != narrow {
			return fmt.Errorf("%s: measured %d, want %d", far, got, narrow)
		}
		if d := time.Since(start); d > 12*time.Second {
			return errors.New("too slow: " + d.String())
		}
	}
	_, err := PathMTU(ctx, netip.Addr{}, netip.MustParseAddr("198.51.100.77"))
	if err == nil {
		return errors.New("a silent host has an MTU")
	}
	return nil
}
