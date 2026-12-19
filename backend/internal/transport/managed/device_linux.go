//go:build linux

package managed

import (
	"syscall"

	"golang.org/x/sys/unix"
)

func bindDevice(name string) func(string, string, syscall.RawConn) error {
	return func(_, _ string, c syscall.RawConn) error {
		var result error
		if err := c.Control(func(fd uintptr) { result = unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, name) }); err != nil {
			return err
		}
		return result
	}
}
