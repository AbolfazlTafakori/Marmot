package tun

import (
	"fmt"
	"net"
	"net/netip"
	"os"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// Open creates a non-persistent, exclusive point-to-point Linux TUN.
// Closing the file removes the interface and its connected route.
func Open(name string, local, peer netip.Addr, mtu int) (*os.File, error) {
	return OpenRoutes(name, local, peer, mtu, Routes{})
}

// OpenRoutes creates a link and adds only peer and remote network routes.
func OpenRoutes(name string, local, peer netip.Addr, mtu int, routes Routes) (*os.File, error) {
	if err := Validate(name, local, peer, mtu); err != nil {
		return nil, err
	}
	req, err := unix.NewIfreq(name)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = unix.Close(fd)
		}
	}()
	req.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI | unix.IFF_TUN_EXCL)
	if err := unix.IoctlIfreq(fd, unix.TUNSETIFF, req); err != nil {
		return nil, fmt.Errorf("create %s: %w", name, err)
	}
	link, err := netlink.LinkByName(name)
	if err != nil {
		return nil, err
	}
	if err := ConfigureLink(link, local, peer, mtu, routes); err != nil {
		return nil, err
	}
	ok = true
	// Register with the Go poller only after TUNSETIFF attaches the queue.
	return os.NewFile(uintptr(fd), name), nil
}

// ConfigureLink sets addresses and private routes on an exclusively owned interface.
func ConfigureLink(link netlink.Link, local, peer netip.Addr, mtu int, routes Routes) error {
	if err := netlink.LinkSetMTU(link, mtu); err != nil {
		return err
	}
	addr := &netlink.Addr{IPNet: &net.IPNet{IP: local.AsSlice(), Mask: net.CIDRMask(local.BitLen(), local.BitLen())}}
	if local.Is6() {
		addr.Flags = unix.IFA_F_NODAD
	}
	if err := netlink.AddrAdd(link, addr); err != nil {
		return err
	}
	if err := netlink.LinkSetUp(link); err != nil {
		return err
	}
	for _, prefix := range append([]netip.Prefix{netip.PrefixFrom(peer, peer.BitLen())}, routes.remote...) {
		route := &netlink.Route{LinkIndex: link.Attrs().Index, Dst: &net.IPNet{IP: prefix.Addr().AsSlice(), Mask: net.CIDRMask(prefix.Bits(), peer.BitLen())}, Src: local.AsSlice(), Scope: netlink.SCOPE_LINK}
		if err := netlink.RouteAdd(route); err != nil {
			return fmt.Errorf("add route %s: %w", prefix, err)
		}
	}
	return nil
}
