package socketbuf

import (
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// TuneReceive increases the burst budget for a UDP receive queue.
// Linux accounts socket metadata as well as payload against SO_RCVBUF.
// Leave room for a burst while the reader is descheduled during a switch.
// These are queue ceilings, not up-front allocations. A larger
// host default stays.
func TuneReceive(sock syscall.Conn, shared bool) {
	target := 512 << 10
	if shared {
		target = 2 << 20
	}
	tune(sock, target)
}

// TuneFanIn is for a service socket shared by thousands of independent
// UDP senders. Never apply this ceiling to each individual client.
func TuneFanIn(sock *net.UDPConn) { tune(sock, 8<<20) }

// TuneLane is for a socket that carries a whole lane between two nodes. At
// some hundred Mbit/s a smaller queue overflows whenever the reader misses a
// few milliseconds, and the lane then slows down for loss the path never had.
func TuneLane(sock syscall.Conn) { tune(sock, 4<<20) }

func tune(sock syscall.Conn, target int) {
	raw, err := sock.SyscallConn()
	if err != nil {
		return
	}
	_ = raw.Control(func(fd uintptr) {
		current, err := unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVBUF)
		if err == nil && current < target {
			// Linux doubles the requested value when accounting for overhead.
			// The forced form ignores rmem_max, often 208 KiB, and needs
			// CAP_NET_ADMIN, which the service has.
			if unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVBUFFORCE, target/2) != nil {
				_ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVBUF, target/2)
			}
		}
	})
}
