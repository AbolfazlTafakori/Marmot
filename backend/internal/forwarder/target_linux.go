package forwarder

import (
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// Linux normally probes ports of one parity before trying the other.
// With many connections to one backend the first half can be exhausted.
// A per-socket range selects single-step probing on supporting kernels.
// The lower bound 1 and unset upper bound preserve the namespace bounds.
// No bind, port reuse, sysctl modification or privileged setup is needed.
// See inet_sk_get_local_port_range and __inet_hash_connect in Linux.
const targetPortRange = 1

func tuneTargetDialer(d *net.Dialer) {
	d.Control = func(_, _ string, raw syscall.RawConn) error {
		return raw.Control(func(fd uintptr) {
			// Older kernels and restricted namespaces retain default allocation.
			_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_LOCAL_PORT_RANGE, targetPortRange)
		})
	}
}
