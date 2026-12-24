//go:build !linux

package rawip

import (
	"context"
	"net/netip"

	"marmot/internal/transport"
)

func dial(context.Context, string, transport.Endpoint, netip.Addr) (transport.Conn, error) {
	return nil, errPlatform
}

func listen(context.Context, string, transport.ListenConfig) (transport.Listener, error) {
	return nil, errPlatform
}
