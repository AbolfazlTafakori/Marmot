package steering

import (
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// readPrefix takes only bytes already queued. Never wait for a client to
// speak first: protocols such as SSH may start with a server greeting.
func readPrefix(c net.Conn) []byte {
	sc, ok := c.(syscall.Conn)
	if !ok {
		return nil
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return nil
	}
	var buf [2048]byte
	var n int
	if err = raw.Read(func(fd uintptr) bool {
		n, _, _ = unix.Recvfrom(int(fd), buf[:], unix.MSG_DONTWAIT)
		return true
	}); err != nil || n <= 0 {
		return nil
	}
	return buf[:n]
}
