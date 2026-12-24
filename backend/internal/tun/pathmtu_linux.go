package tun

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/unix"
)

// PathMTU finds the largest packet that reaches dst unfragmented. It sends
// echo requests that no router may fragment, so it does not rely on ICMP
// errors, which many networks drop. It fails when dst does not answer pings.
func PathMTU(ctx context.Context, src, dst netip.Addr) (int, error) {
	fd, err := pingSocket(src, dst)
	if err != nil {
		return 0, err
	}
	defer func() { _ = unix.Close(fd) }()
	level, opt, header := unix.IPPROTO_IP, unix.IP_MTU, 28
	if dst.Is6() {
		level, opt, header = unix.IPPROTO_IPV6, unix.IPV6_MTU, 48
	}
	high, err := unix.GetsockoptInt(fd, level, opt)
	if err != nil {
		return 0, err
	}
	high = min(high, 9100)
	low := 1000
	seq, wait := 0, 700*time.Millisecond
	fits := func(size, tries int) bool {
		for range tries {
			seq++
			if echo(ctx, fd, dst.Is6(), seq, size-header, wait) {
				return true
			}
		}
		return false
	}
	// The first answer may wait for neighbour discovery on the way.
	if !fits(low, 5) {
		return 0, errors.New("the far server does not answer pings")
	}
	if start := time.Now(); fits(low, 1) {
		wait = min(wait, max(4*time.Since(start), 150*time.Millisecond))
	}
	// The usual sizes first: most paths need one or two probes.
	for _, size := range []int{high, 1500, 1492, 1420, 1400} {
		if size <= low || size > high {
			continue
		}
		if fits(size, 2) {
			low = size
			break
		}
		high = size - 1
	}
	for low < high && ctx.Err() == nil {
		mid := (low + high + 1) / 2
		if fits(mid, 2) {
			low = mid
		} else {
			high = mid - 1
		}
	}
	return low, ctx.Err()
}

// pingSocket needs no privilege where ping_group_range allows it, and
// CAP_NET_RAW elsewhere.
func pingSocket(src, dst netip.Addr) (int, error) {
	domain, proto, level, opt, probe := unix.AF_INET, unix.IPPROTO_ICMP, unix.IPPROTO_IP, unix.IP_MTU_DISCOVER, unix.IP_PMTUDISC_PROBE
	if dst.Is6() {
		domain, proto, level, opt, probe = unix.AF_INET6, unix.IPPROTO_ICMPV6, unix.IPPROTO_IPV6, unix.IPV6_MTU_DISCOVER, unix.IPV6_PMTUDISC_PROBE
	}
	address := func(a netip.Addr) unix.Sockaddr {
		if a.Is6() {
			return &unix.SockaddrInet6{Addr: a.As16()}
		}
		return &unix.SockaddrInet4{Addr: a.As4()}
	}
	fd, err := unix.Socket(domain, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, proto)
	if err != nil {
		if fd, err = unix.Socket(domain, unix.SOCK_RAW|unix.SOCK_CLOEXEC, proto); err != nil {
			return -1, os.NewSyscallError("ping socket", err)
		}
	}
	if err = unix.SetsockoptInt(fd, level, opt, probe); err == nil && src.IsValid() && !src.IsUnspecified() {
		err = unix.Bind(fd, address(src))
	}
	if err == nil {
		err = unix.Connect(fd, address(dst))
	}
	if err != nil {
		_ = unix.Close(fd)
		return -1, os.NewSyscallError("ping socket", err)
	}
	return fd, nil
}

// echo sends one echo request with size bytes of data and reports an answer
// that carries all of it.
func echo(ctx context.Context, fd int, v6 bool, seq, size int, wait time.Duration) bool {
	var kind icmp.Type = ipv4.ICMPTypeEcho
	if v6 {
		kind = ipv6.ICMPTypeEchoRequest
	}
	// The kernel sets the identifier of an unprivileged socket and the
	// checksum of ICMPv6.
	msg, err := (&icmp.Message{Type: kind, Body: &icmp.Echo{ID: os.Getpid() & 0xffff, Seq: seq, Data: make([]byte, size)}}).Marshal(nil)
	if err != nil {
		return false
	}
	if _, err := unix.Write(fd, msg); err != nil {
		return false // EMSGSIZE: larger than the interface
	}
	buf := make([]byte, 9200)
	for end := time.Now().Add(wait); ctx.Err() == nil; {
		left := time.Until(end)
		if left <= 0 {
			return false
		}
		n, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, int(left/time.Millisecond)+1) //nolint:gosec // a file descriptor
		if err != nil && !errors.Is(err, unix.EINTR) {
			return false
		}
		if n <= 0 {
			continue
		}
		n, err = unix.Read(fd, buf)
		if err != nil {
			continue // an ICMP error reported on the socket
		}
		p := buf[:n]
		if !v6 && len(p) > 20 && p[0]>>4 == 4 { // raw sockets deliver the IP header
			p = p[int(p[0]&15)*4:]
		}
		reply := byte(ipv4.ICMPTypeEchoReply)
		if v6 {
			reply = byte(ipv6.ICMPTypeEchoReply)
		}
		if len(p) == len(msg) && p[0] == reply && p[6] == msg[6] && p[7] == msg[7] {
			return true
		}
	}
	return false
}
