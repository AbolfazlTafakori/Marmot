//go:build !linux

package tcp

import "syscall"

// TuneLane sets the socket options of an inter-node connection.
func TuneLane(syscall.Conn) {}
