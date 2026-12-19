//go:build !linux

package managed

import (
	"errors"
	"syscall"
)

func bindDevice(name string) func(string, string, syscall.RawConn) error {
	return func(_, _ string, c syscall.RawConn) error {
		return errors.New("managed interface binding requires Linux")
	}
}
