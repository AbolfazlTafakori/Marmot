//go:build !linux

package udp

import "net"

func tuneReceive(_ *net.UDPConn, _ bool) {}
