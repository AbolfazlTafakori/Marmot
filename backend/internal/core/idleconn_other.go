//go:build !linux

package core

import "net"

// IdleConn reads a TCP connection without holding a buffer while it waits.
type IdleConn struct{}

// NewIdleConn returns nil: this platform reads the ordinary way.
func NewIdleConn(net.Conn) *IdleConn { return nil }

// ReadBuf implements BufReader.
func (*IdleConn) ReadBuf(int) (*[]byte, error) { return nil, net.ErrClosed }
