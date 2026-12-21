//go:build !linux

package steering

import "net"

func readPrefix(net.Conn) []byte { return nil }
