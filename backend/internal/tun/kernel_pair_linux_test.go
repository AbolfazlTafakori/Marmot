package tun

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// inNamespace runs f on a thread of its own in a new network namespace. The
// thread, and the namespace with it, dies when f returns.
func inNamespace(f func() error) <-chan error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread() // never unlocked
		if err := unix.Unshare(unix.CLONE_NEWNET); err != nil {
			done <- err
			return
		}
		done <- f()
	}()
	return done
}

func addressUp(name string, addrs ...string) error {
	l, err := netlink.LinkByName(name)
	if err != nil {
		return err
	}
	for _, a := range addrs {
		addr, err := netlink.ParseAddr(a)
		if err != nil {
			return err
		}
		if addr.IP.To4() == nil {
			addr.Flags = unix.IFA_F_NODAD
		}
		if err := netlink.AddrAdd(l, addr); err != nil {
			return err
		}
	}
	return netlink.LinkSetUp(l)
}

// TestKernelPairs carries a datagram both ways over every mode, between two
// network namespaces. It needs CAP_SYS_ADMIN and the kernel's modules.
func TestKernelPairs(t *testing.T) {
	if os.Getenv("MARMOT_TEST_NETNS") != "1" {
		t.Skip("set MARMOT_TEST_NETNS=1 with CAP_SYS_ADMIN")
	}
	for mode, k := range kernelModes {
		for _, v6 := range []bool{false, true} {
			for _, inner6 := range []bool{false, true} {
				if v6 && !k.outer6 || !v6 && !k.outer4 || inner6 && !k.inner6 || !inner6 && !k.inner4 {
					continue
				}
				name := mode + map[bool]string{false: "/over4", true: "/over6"}[v6] + map[bool]string{false: "/ipv4", true: "/ipv6"}[inner6]
				t.Run(name, func(t *testing.T) { kernelPair(t, mode, v6, inner6) })
			}
		}
	}
}

func kernelPair(t *testing.T, mode string, v6, inner6 bool) {
	src, dst := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
	if v6 {
		src, dst = netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("2001:db8::2")
	}
	left, right := netip.MustParseAddr("10.9.0.1"), netip.MustParseAddr("10.9.0.2")
	if inner6 {
		left, right = netip.MustParseAddr("fd44::1"), netip.MustParseAddr("fd44::2")
	}
	if mode == "isatap" {
		left, right = ISATAPAddr(1, src), ISATAPAddr(1, dst)
	}
	if mode == "6to4" {
		left, right = SixToFour(src), SixToFour(dst)
	}
	port, key := 0, kernelModes[mode].minKey
	if KernelPort(mode) {
		port = 41005
	}
	// The automatic MTU on a 1500-byte path: a full packet must pass whole.
	mtu := LinkMTU(1500, KernelOverhead(mode), v6, inner6)
	payload := mtu - 28
	if inner6 {
		payload = mtu - 48
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	type side struct {
		ready chan struct{}
		up    chan struct{}
	}
	a, b := side{make(chan struct{}), make(chan struct{})}, side{make(chan struct{}), make(chan struct{})}
	peerNS := make(chan int, 1)
	wait := func(c chan struct{}) error {
		select {
		case <-c:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	run := func(s side, from, to, local, peer netip.Addr, traffic func() error) error {
		linkCtx, stop := context.WithCancel(ctx)
		defer stop()
		var failed error
		err := Link{Mode: mode, Name: "mtk", Src: from, Dst: to, Local: local, Peer: peer, MTU: mtu, Port: port, Key: key,
			Secret: bytes.Repeat([]byte{7}, 32), Client: from == src}.Run(linkCtx, func() {
			close(s.up)
			failed = traffic()
			stop()
		})
		if err == nil {
			if _, e := net.InterfaceByName("mtk"); e == nil {
				err = errors.New("interface retained")
			}
		}
		return errors.Join(failed, err)
	}
	server := inNamespace(func() error {
		fd, err := unix.Open("/proc/thread-self/ns/net", unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		peerNS <- fd
		if err := wait(a.ready); err != nil {
			return err
		}
		if err := addressUp("v1", "192.0.2.2/24", "2001:db8::2/64"); err != nil {
			return err
		}
		close(b.ready)
		return run(b, dst, src, right, left, func() error {
			pc, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.AddrPortFrom(right, 5000)))
			if err != nil {
				return err
			}
			defer func() { _ = pc.Close() }()
			_ = pc.SetDeadline(time.Now().Add(8 * time.Second))
			buf := make([]byte, 2000)
			n, from, err := pc.ReadFromUDPAddrPort(buf)
			if err != nil {
				return err
			}
			for range 3 {
				_, err = pc.WriteToUDPAddrPort(buf[:n], from)
			}
			time.Sleep(100 * time.Millisecond)
			return err
		})
	})
	client := inNamespace(func() error {
		var fd int
		select {
		case fd = <-peerNS:
		case <-ctx.Done():
			return ctx.Err()
		}
		defer func() { _ = unix.Close(fd) }()
		attrs := netlink.NewLinkAttrs()
		attrs.Name = "v0"
		if err := netlink.LinkAdd(&netlink.Veth{LinkAttrs: attrs, PeerName: "v1"}); err != nil {
			return err
		}
		v1, err := netlink.LinkByName("v1")
		if err != nil {
			return err
		}
		if err := netlink.LinkSetNsFd(v1, fd); err != nil {
			return err
		}
		close(a.ready)
		if err := errors.Join(addressUp("v0", "192.0.2.1/24", "2001:db8::1/64"), wait(b.ready)); err != nil {
			return err
		}
		return run(a, src, dst, left, right, func() error {
			if err := wait(b.up); err != nil {
				return err
			}
			c, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(right, 5000)))
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			msg, buf := make([]byte, payload), make([]byte, 2000)
			for range 30 {
				_, _ = c.Write(msg)
				_ = c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
				if n, err := c.Read(buf); err == nil && n == len(msg) {
					return nil
				}
			}
			return errors.New("no answer through the tunnel")
		})
	})
	if err := errors.Join(<-client, <-server); err != nil {
		if errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOENT) {
			t.Skipf("this kernel has no %s: %v", mode, err)
		}
		t.Fatal(err)
	}
}
