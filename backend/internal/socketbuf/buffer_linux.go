package socketbuf

import (
	"net"

	"golang.org/x/sys/unix"
)

// TuneReceive increases the burst budget for a UDP receive queue.
// Linux accounts socket metadata as well as payload against SO_RCVBUF.
// Leave room for a burst while the reader is descheduled during a switch.
// These are queue ceilings, not up-front allocations. Respect net.core.rmem_max
// and leave a larger host default alone.
func TuneReceive(sock *net.UDPConn, shared bool) {
	target := 512 << 10
	if shared {
		target = 2 << 20
	}
	tune(sock, target)
}

// TuneFanIn is for a service socket shared by thousands of independent
// UDP senders. Never apply this ceiling to each individual client.
func TuneFanIn(sock *net.UDPConn) { tune(sock, 8<<20) }

func tune(sock *net.UDPConn, target int) {
	raw, err := sock.SyscallConn()
	if err != nil {
		return
	}
	_ = raw.Control(func(fd uintptr) {
		current, err := unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVBUF)
		if err == nil && current < target {
			// Linux doubles the requested value when accounting for overhead.
			_ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVBUF, target/2)
		}
	})
}
