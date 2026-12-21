//go:build !linux

package forwarder

import "net"

func tuneTargetDialer(*net.Dialer) {}
