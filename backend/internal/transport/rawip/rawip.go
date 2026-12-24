// Package rawip carries the udp transport's packets (ADR-0016) inside other
// IP protocols, for networks that throttle or block UDP and ordinary TCP
// connections (ADR-0025):
//
//   - faketcp: segments of what looks like one TCP connection. There is no
//     retransmission or window behind them, so loss does not stall the tunnel
//     as it does over real TCP.
//   - icmp: echo requests and replies.
//   - raw-gre, raw-esp, raw-l2tp, raw-etherip, raw-ipip, raw-6in4, raw-sctp:
//     packets of those protocols, whose headers carry nothing but what a
//     filter looks at. The body is masked like that of the udp transport.
//
// All need Linux and CAP_NET_RAW, and faketcp CAP_NET_ADMIN as well, since
// recent kernels ask for it to filter a TCP socket. Every packet carries an address this host
// owns (ADR-0005), and no firewall rule is installed.
package rawip

import (
	"context"
	"errors"
	"net/netip"

	"marmot/internal/transport"
)

// Registered transport names.
const (
	FakeTCP = "faketcp"
	ICMP    = "icmp"
)

func init() {
	for _, name := range Names() {
		transport.Register(rawTransport{name})
	}
}

var errPlatform = errors.New("rawip: needs Linux")

type rawTransport struct{ name string }

// Name implements transport.Transport.
func (t rawTransport) Name() string { return t.name }

// Kind implements transport.Transport.
func (rawTransport) Kind() transport.Kind { return transport.Datagram }

// Dial implements transport.Transport.
func (t rawTransport) Dial(ctx context.Context, ep transport.Endpoint, local netip.Addr) (transport.Conn, error) {
	ep.Addr = netip.AddrPortFrom(ep.Addr.Addr().Unmap(), ep.Addr.Port())
	return dial(ctx, t.name, ep, local.Unmap())
}

// Listen implements transport.Transport.
func (t rawTransport) Listen(ctx context.Context, cfg transport.ListenConfig) (transport.Listener, error) {
	return listen(ctx, t.name, cfg)
}
