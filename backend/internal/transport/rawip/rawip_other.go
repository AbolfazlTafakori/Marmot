//go:build !linux

package rawip

import (
	"context"
	"errors"
	"net/netip"

	"marmot/internal/transport"
)

var errPlatform = errors.New("rawip: needs Linux")

func dial(context.Context, string, transport.Endpoint, netip.Addr) (transport.Conn, error) {
	return nil, errPlatform
}

func listen(context.Context, string, transport.ListenConfig) (transport.Listener, error) {
	return nil, errPlatform
}
