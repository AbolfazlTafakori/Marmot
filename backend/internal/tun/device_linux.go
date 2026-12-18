package tun

import (
	"fmt"
	"net/netip"
	"os"

	"golang.org/x/sys/unix"
)

// Open creates a non-persistent, exclusive point-to-point Linux TUN.
// Closing the file removes the interface and its connected route.
func Open(name string, local, peer netip.Addr, mtu int) (*os.File, error) {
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
	sock, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unix.Close(sock) }()
	req.SetUint32(uint32(mtu))
	if err := unix.IoctlIfreq(sock, unix.SIOCSIFMTU, req); err != nil {
		return nil, err
	}
	for _, item := range []struct {
		op uint
		ip netip.Addr
	}{
		{unix.SIOCSIFADDR, local}, {unix.SIOCSIFNETMASK, netip.AddrFrom4([4]byte{255, 255, 255, 255})}, {unix.SIOCSIFDSTADDR, peer},
	} {
		if err := req.SetInet4Addr(item.ip.AsSlice()); err != nil {
			return nil, err
		}
		if err := unix.IoctlIfreq(sock, item.op, req); err != nil {
			return nil, err
		}
	}
	if err := unix.IoctlIfreq(sock, unix.SIOCGIFFLAGS, req); err != nil {
		return nil, err
	}
	req.SetUint16(req.Uint16() | unix.IFF_UP)
	if err := unix.IoctlIfreq(sock, unix.SIOCSIFFLAGS, req); err != nil {
		return nil, err
	}
	ok = true
	// Register with the Go poller only after TUNSETIFF attaches the queue.
	return os.NewFile(uintptr(fd), name), nil
}
