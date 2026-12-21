package forwarder

import (
	"net"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestTargetPortAllocation(t *testing.T) {
	for _, network := range []string{"tcp4", "tcp6"} {
		t.Run(network, func(t *testing.T) {
			addr := "127.0.0.1:0"
			if network == "tcp6" {
				addr = "[::1]:0"
			}
			ln, err := net.Listen(network, addr)
			if err != nil {
				if network == "tcp6" {
					t.Skip(err)
				}
				t.Fatal(err)
			}
			defer ln.Close()
			d := net.Dialer{Timeout: time.Second * 3}
			tuneTargetDialer(&d)
			c, err := d.DialContext(t.Context(), network, ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			raw, err := c.(*net.TCPConn).SyscallConn()
			if err != nil {
				t.Fatal(err)
			}
			var got int
			var optErr error
			if err = raw.Control(func(fd uintptr) {
				got, optErr = unix.GetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_LOCAL_PORT_RANGE)
			}); err != nil {
				t.Fatal(err)
			}
			if optErr == unix.ENOPROTOOPT {
				t.Skip("default allocation on older kernels")
			}
			if optErr != nil || got != targetPortRange {
				t.Fatalf("range=%d error=%v", got, optErr)
			}
		})
	}
}

// Run only in an isolated network namespace with enough file descriptors.
// Keep both ends open to expose the cost of a dense destination tuple.
func TestTargetDialCapacity(t *testing.T) {
	if os.Getenv("MARMOT_TARGET_CAPACITY") != "1" {
		t.Skip("requires isolated loopback and 50k descriptors")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	d := net.Dialer{Timeout: 5 * time.Second}
	if os.Getenv("MARMOT_TARGET_BASELINE") != "1" {
		tuneTargetDialer(&d)
	}
	var held []net.Conn
	defer func() {
		for _, c := range held {
			_ = c.Close()
		}
	}()
	start := time.Now()
	for i := 1; i <= 20000; i++ {
		c, err := d.DialContext(t.Context(), "tcp4", ln.Addr().String())
		if err != nil {
			t.Fatal(i, err)
		}
		held = append(held, c)
		peer, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, peer)
		if i%5000 == 0 {
			t.Logf("established=%d elapsed=%v", i, time.Since(start))
		}
	}
}
