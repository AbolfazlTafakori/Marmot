// Package testports reserves real sockets while integration fixtures are configured.
package testports

import (
	"fmt"
	"net"
	"os"
	"sync/atomic"
	"testing"
)

// Shared by fixture allocations so an unbound number is not handed
// to the next service while the external daemon is starting.
var sequence atomic.Uint32

func init() {
	// Adjacent test processes (e.g. node and smoke) use different offsets.
	sequence.Store(uint32(os.Getpid()%15000) * 997)
}

// Available checks both protocols outside the usual client ephemeral range.
// For fixtures that can hold sockets until startup, use Group directly.
func Available(t testing.TB) uint16 {
	t.Helper()
	reserve, release := Group(t)
	defer release()
	return reserve()
}

// Group holds each port on both protocols until the owner is about to start.
// Release is idempotent. A different process can still bind after release.
func Group(t testing.TB) (reserve func() uint16, release func()) {
	t.Helper()
	var held []func() error
	release = func() {
		for _, closeSocket := range held {
			_ = closeSocket()
		}
		held = nil
	}
	t.Cleanup(release)
	return func() uint16 {
		t.Helper()
		var lastErr error
		for range 1024 {
			// Avoid sequential ephemeral ranges reserved by Windows virtualization.
			// These sockets never accept traffic and are released just before startup.
			port := 15000 + int(sequence.Add(1)%15000)
			addr := fmt.Sprintf(":%d", port)
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				lastErr = err
				continue
			}
			pc, err := net.ListenPacket("udp", addr)
			if err != nil {
				lastErr = err
				_ = ln.Close()
				continue
			}
			held = append(held, ln.Close, pc.Close)
			return uint16(port)
		}
		t.Fatalf("cannot reserve a common TCP and UDP port: %v", lastErr)
		return 0
	}, release
}
