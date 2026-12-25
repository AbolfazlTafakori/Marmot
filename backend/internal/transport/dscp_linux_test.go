//go:build linux

package transport

import (
	"context"
	"net"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func readTOS(t *testing.T, network, addr string, opt int) int {
	t.Helper()
	lc := net.ListenConfig{Control: ChainControl(nil, DSCPControl(46))}
	pc, err := lc.ListenPacket(context.Background(), network, addr)
	if err != nil {
		t.Skipf("listen %s: %v", network, err)
	}
	defer func() { _ = pc.Close() }()
	rc, err := pc.(*net.UDPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var got int
	if err := rc.Control(func(fd uintptr) {
		lvl := unix.SOL_IP
		if opt == unix.IPV6_TCLASS {
			lvl = unix.SOL_IPV6
		}
		got, _ = unix.GetsockoptInt(int(fd), lvl, opt)
	}); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestDSCPControlSetsTOS(t *testing.T) {
	if got, want := readTOS(t, "udp4", "127.0.0.1:0", unix.IP_TOS), 46<<2; got != want {
		t.Errorf("IPv4 IP_TOS = %d, want %d", got, want)
	}
	if got, want := readTOS(t, "udp6", "[::1]:0", unix.IPV6_TCLASS), 46<<2; got != want {
		t.Errorf("IPv6 IPV6_TCLASS = %d, want %d", got, want)
	}
}

func TestChainControlOrder(t *testing.T) {
	var order []int
	a := func(string, string, syscall.RawConn) error { order = append(order, 1); return nil }
	b := func(string, string, syscall.RawConn) error { order = append(order, 2); return nil }
	_ = ChainControl(a, b)("udp", "", nil)
	if len(order) != 2 || order[0] != 1 || order[1] != 2 {
		t.Errorf("hooks ran in %v, want [1 2]", order)
	}
}
