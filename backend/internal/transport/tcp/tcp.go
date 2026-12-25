// Package tcp is the plain TCP transport.
package tcp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"

	"golang.org/x/net/proxy"

	"marmot/internal/transport"
)

// Name is the registered transport name.
const Name = "tcp"

// keepAlive is short so a dead path is noticed by the kernel too, not only
// by the session's PING probing.
const keepAlive = 15 * time.Second

func init() { transport.Register(Transport{}) }

// Transport dials and listens on raw TCP.
type Transport struct{}

// Name implements transport.Transport.
func (Transport) Name() string { return Name }

// Kind implements transport.Transport.
func (Transport) Kind() transport.Kind { return transport.Stream }

// Dial implements transport.Transport.
func (Transport) Dial(ctx context.Context, ep transport.Endpoint, local netip.Addr) (transport.Conn, error) {
	key, masked, record, text, err := maskOptions(ep.Options)
	if err != nil {
		return nil, err
	}
	socks, err := transport.StringOption(ep.Options, "socks", "")
	if err != nil {
		return nil, err
	}
	var c net.Conn
	if socks != "" {
		// Route through a local SOCKS5 proxy, such as the one a managed
		// naive client exposes, so the lane rides whatever that proxy carries.
		c, err = dialSOCKS(ctx, socks, ep.Addr)
	} else {
		c, err = DialTCP(ctx, ep.Addr, local)
	}
	if err != nil {
		return nil, err
	}
	if masked {
		return wrapMask(c, key, record, text), nil
	}
	return c, nil
}

// dialSOCKS connects to addr through a SOCKS5 proxy.
func dialSOCKS(ctx context.Context, proxyAddr string, addr netip.AddrPort) (net.Conn, error) {
	d, err := proxy.SOCKS5("tcp", proxyAddr, nil, proxy.Direct)
	if err != nil {
		return nil, fmt.Errorf("tcp: socks proxy %q: %w", proxyAddr, err)
	}
	cd, ok := d.(proxy.ContextDialer)
	if !ok {
		return nil, errors.New("tcp: socks dialer has no context support")
	}
	c, err := cd.DialContext(ctx, "tcp", addr.String())
	if err != nil {
		return nil, fmt.Errorf("tcp: dial %s via socks: %w", addr, err)
	}
	return c, nil
}

// DialTCP opens a TCP connection with Marmot's socket settings. Other
// transports that run over TCP use it as their base.
func DialTCP(ctx context.Context, addr netip.AddrPort, local netip.Addr) (*net.TCPConn, error) {
	d := net.Dialer{KeepAlive: keepAlive}
	d.SetMultipathTCP(false)
	if local.IsValid() {
		d.LocalAddr = &net.TCPAddr{IP: local.AsSlice()}
		d.Control = transport.FreebindControl // a rotating /64 source (ADR-0018)
	}
	c, err := d.DialContext(ctx, "tcp", addr.String())
	if err != nil {
		return nil, fmt.Errorf("tcp dial %s: %w", addr, err)
	}
	tc := c.(*net.TCPConn)
	// Records are already sized; Nagle would only add latency.
	_ = tc.SetNoDelay(true)
	TuneLane(tc)
	return tc, nil
}

// Listen implements transport.Transport.
func (Transport) Listen(ctx context.Context, cfg transport.ListenConfig) (transport.Listener, error) {
	key, masked, record, text, err := maskOptions(cfg.Options)
	if err != nil {
		return nil, err
	}
	localOnly, err := transport.BoolOption(cfg.Options, "loopback_only", false)
	if err != nil {
		return nil, err
	}
	if localOnly {
		cfg.Addr = netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), cfg.Addr.Port())
	}
	l, err := ListenTCP(ctx, cfg.Addr)
	if err != nil {
		return nil, err
	}
	return listener{TCPListener: l, key: key, masked: masked, record: record, text: text}, nil
}

// ListenTCP opens a TCP listener with Marmot's socket settings.
func ListenTCP(ctx context.Context, addr netip.AddrPort) (*net.TCPListener, error) {
	lc := net.ListenConfig{KeepAlive: keepAlive}
	// Go listens with MPTCP where it can. The kernel then takes the options
	// of TuneLane but does not hand all of them to the sockets it accepts.
	lc.SetMultipathTCP(false)
	l, err := lc.Listen(ctx, "tcp", addr.String())
	if err != nil {
		return nil, fmt.Errorf("tcp listen %s: %w", addr, err)
	}
	tl := l.(*net.TCPListener)
	TuneLane(tl)
	return tl, nil
}

type listener struct {
	*net.TCPListener
	key    [32]byte
	masked bool
	record bool
	text   bool
}

func (l listener) Accept() (transport.Conn, error) {
	c, err := l.AcceptTCP()
	if err != nil {
		return nil, err
	}
	_ = c.SetNoDelay(true)
	if l.masked {
		return wrapMask(c, l.key, l.record, l.text), nil
	}
	return c, nil
}
