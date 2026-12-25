//go:build linux

package transport

import (
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// DSCPControl marks every packet of a socket with a Differentiated Services
// code point so the network, and the host's own queue, may keep interactive or
// gaming traffic ahead of bulk flows (ADR-0025). dscp is a 0–63 code point; it
// goes in the high six bits of the IPv4 TOS byte or the IPv6 traffic class.
// Setting the socket priority asks the local qdisc for the same, within what an
// unprivileged process may request. A failure is not fatal: the lane still runs
// unmarked, so this never blocks a connection.
func DSCPControl(dscp int) func(network, address string, c syscall.RawConn) error {
	tos := dscp << 2
	return func(network, _ string, c syscall.RawConn) error {
		return c.Control(func(fd uintptr) {
			// Mirror FreebindControl's family test; default to IPv4 when the
			// network string carries no family suffix.
			if strings.HasSuffix(network, "6") {
				_ = unix.SetsockoptInt(int(fd), unix.SOL_IPV6, unix.IPV6_TCLASS, tos)
			} else {
				_ = unix.SetsockoptInt(int(fd), unix.SOL_IP, unix.IP_TOS, tos)
			}
			// 6 is TC_PRIO_INTERACTIVE, the highest an unprivileged socket may ask.
			_ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_PRIORITY, 6)
		})
	}
}

// ChainControl runs two socket-control hooks in order, so a dialer or listener
// can both freebind and mark a socket. A nil hook is skipped.
func ChainControl(a, b func(string, string, syscall.RawConn) error) func(string, string, syscall.RawConn) error {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	}
	return func(network, address string, c syscall.RawConn) error {
		if err := a(network, address, c); err != nil {
			return err
		}
		return b(network, address, c)
	}
}

// DSCPSupported reports whether DSCPControl has any effect on this platform.
const DSCPSupported = true
