package tun

import (
	"context"
	"errors"
	"net/netip"
	"syscall"
	"testing"
	"time"
)

// Exercise both protocol families without leaving the local network namespace.
func TestPathMTULoopback(t *testing.T) {
	for _, name := range []string{"127.0.0.1", "::1"} {
		t.Run(name, func(t *testing.T) {
			addr := netip.MustParseAddr(name)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			mtu, err := PathMTU(ctx, addr, addr)
			if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EADDRNOTAVAIL) || errors.Is(err, syscall.EAFNOSUPPORT) {
				t.Skip(err)
			}
			if err != nil || mtu < 1000 || mtu > 9100 {
				t.Fatal(mtu, err)
			}
			cancel()
			if _, err = PathMTU(ctx, addr, addr); err == nil {
				t.Fatal("cancelled probe succeeded")
			}
		})
	}
}
