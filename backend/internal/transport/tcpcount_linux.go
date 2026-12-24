package transport

import (
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// TCPCounter reads what the kernel counted on the socket below a connection.
type TCPCounter struct{ raw syscall.RawConn }

// NewTCPCounter finds the TCP socket below c. It returns nil if there is none
// of our own, for example behind an HTTP library.
func NewTCPCounter(c any) *TCPCounter {
	for {
		if tc, ok := c.(*net.TCPConn); ok {
			raw, err := tc.SyscallConn()
			if err != nil {
				return nil
			}
			return &TCPCounter{raw}
		}
		n, ok := c.(interface{ NetConn() net.Conn })
		if !ok {
			return nil
		}
		c = n.NetConn()
	}
}

// Segments returns how many segments were sent, and how many of them again.
func (t *TCPCounter) Segments() (sent, resent uint32, ok bool) {
	err := t.raw.Control(func(fd uintptr) {
		info, err := unix.GetsockoptTCPInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_INFO)
		if err == nil {
			sent, resent, ok = info.Segs_out, info.Total_retrans, true
		}
	})
	return sent, resent, ok && err == nil
}
