//go:build !linux

package socketbuf

import "net"

// TuneReceive increases the burst budget for a UDP receive queue.
func TuneReceive(_ *net.UDPConn, _ bool) {}
