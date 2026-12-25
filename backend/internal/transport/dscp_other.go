//go:build !linux

package transport

import "syscall"

// DSCPControl is a no-op off Linux.
func DSCPControl(int) func(string, string, syscall.RawConn) error { return nil }

// ChainControl returns whichever hook is non-nil, preferring a.
func ChainControl(a, b func(string, string, syscall.RawConn) error) func(string, string, syscall.RawConn) error {
	if a != nil {
		return a
	}
	return b
}

// DSCPSupported reports whether DSCPControl has any effect on this platform.
const DSCPSupported = false
