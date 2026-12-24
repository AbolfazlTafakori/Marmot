package tcp

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// laneUnsent is a few milliseconds of data at some hundred Mbit/s.
const laneUnsent = 128 << 10

// TuneLane selects BBR for an inter-node connection. A lane carries many
// users, and loss-based congestion control turns a fraction of a percent
// of random loss into a stall for all of them. A congestion control the
// administrator chose over the kernel's stock ones is kept, and a kernel
// without BBR, or without the right to use it, changes nothing. Sockets a
// listener accepts inherit its choice.
//
// It also keeps the data the kernel has not sent yet small. The session can
// then leave the window to the kernel: what waits stays with the session,
// which decides late what goes first.
func TuneLane(c syscall.Conn) {
	raw, err := c.SyscallConn()
	if err != nil {
		return
	}
	_ = raw.Control(func(fd uintptr) {
		switch cc, err := unix.GetsockoptString(int(fd), unix.IPPROTO_TCP, unix.TCP_CONGESTION); {
		case err != nil:
		case cc == "cubic", cc == "reno":
			_ = unix.SetsockoptString(int(fd), unix.IPPROTO_TCP, unix.TCP_CONGESTION, "bbr")
		}
		_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_NOTSENT_LOWAT, laneUnsent)
	})
}
