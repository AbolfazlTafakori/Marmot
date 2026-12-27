//go:build !linux

package socketbuf

import (
	"net"
	"syscall"
)

// TuneFanIn leaves the UDP socket unchanged on non-Linux platforms.
func TuneFanIn(_ *net.UDPConn) {}

// TuneReceive increases the burst budget for a UDP receive queue.
func TuneReceive(_ syscall.Conn, _ bool) {}

// TuneLane is for a socket that carries a whole lane between two nodes.
func TuneLane(_ syscall.Conn) {}
