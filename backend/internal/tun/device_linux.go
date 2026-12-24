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
	f, err := CreateExclusive(name, false)
	if err != nil {
		return nil, err
	}
	link, err := netlink.LinkByName(name)
	if err == nil {
		err = ConfigureLink(link, local, peer, mtu, routes)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// CreateExclusive attaches a new queue. Only consumers supporting virtio
// headers may request offloads. A pre-existing interface is never adopted.
func CreateExclusive(name string, offload bool) (*os.File, error) {
	if !validName.MatchString(name) {
		return nil, fmt.Errorf("invalid TUN name")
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
	flags := uint16(unix.IFF_TUN | unix.IFF_NO_PI | unix.IFF_TUN_EXCL)
	if offload {
		flags |= unix.IFF_VNET_HDR
	}
	req.SetUint16(flags)
	if err := unix.IoctlIfreq(fd, unix.TUNSETIFF, req); err != nil {
		return nil, fmt.Errorf("create %s: %w", name, err)
	}
	ok = true
	// Register with the Go poller only after TUNSETIFF attaches the queue.
	return os.NewFile(uintptr(fd), name), nil
}

// ConfigureLink sets addresses and private routes on an exclusively owned interface.
func ConfigureLink(link netlink.Link, local, peer netip.Addr, mtu int, routes Routes) error {
	return configureLink(link, local, peer, local.BitLen(), mtu, routes)
}

func configureLink(link netlink.Link, local, peer netip.Addr, bits, mtu int, routes Routes) error {
	if err := netlink.LinkSetMTU(link, mtu); err != nil {
		return err
	}
	addr := &netlink.Addr{IPNet: &net.IPNet{IP: local.AsSlice(), Mask: net.CIDRMask(bits, local.BitLen())}}
	if local.Is6() {
		addr.Flags = unix.IFA_F_NODAD | unix.IFA_F_NOPREFIXROUTE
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
