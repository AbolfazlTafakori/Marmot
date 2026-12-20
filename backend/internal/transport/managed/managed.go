// Package managed binds registered local carriers to ordinary Marmot sessions.
// Only profile references cross the configuration boundary.
package managed

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"marmot/internal/serviceprofile"
	"marmot/internal/transport"
	"marmot/internal/transport/tcp"
	"marmot/internal/transport/udp"
)

// Stream and Packet are the managed transport registry keys.
const (
	Stream = "managed-tcp"
	Packet = "managed-udp"
)

type adapter struct {
	transport.Transport
	load func(string) (serviceprofile.Profile, error)
}

func init() {
	transport.Register(adapter{tcp.Transport{}, registered})
	transport.Register(adapter{udp.Transport{}, registered})
}

func registered(unit string) (serviceprofile.Profile, error) {
	if !slices.Contains(strings.Fields(os.Getenv("MARMOT_MANAGED_UNITS")), unit) {
		return serviceprofile.Profile{}, errors.New("unregistered managed unit")
	}
	return serviceprofile.Load(unit)
}

func (a adapter) Name() string {
	if a.Kind() == transport.Datagram {
		return Packet
	}
	return Stream
}

type binding struct {
	addr   netip.AddrPort
	local  netip.Addr
	device string
}

func (a adapter) resolve(opts map[string]any, addr netip.AddrPort, listen bool) (binding, error) {
	var b binding
	unit, _ := opts["profile"].(string)
	p, err := a.load(unit)
	if err != nil {
		return b, err
	}
	if err := p.Validate(unit); err != nil {
		return b, err
	}
	family := serviceprofile.Owner(unit)
	packet := family == serviceprofile.Datagram
	if packet != (a.Kind() == transport.Datagram) || addr.Port() == 0 {
		return b, errors.New("incompatible managed transport or port")
	}
	switch {
	case packet:
		if listen != (p.Role == "client") {
			return b, errors.New("managed Shabdiz forwards from server to client")
		}
		b.addr, err = netip.ParseAddrPort(p.Peer)
	case family == serviceprofile.Carrier:
		if listen != (p.Role == "server") {
			return b, errors.New("carrier forwards from client to server")
		}
		endpoint := p.Addr
		if listen {
			endpoint = p.Peer
		}
		b.addr, err = netip.ParseAddrPort(endpoint)
	default:
		b.device = p.Device
		b.local, err = netip.ParseAddr(p.Local)
		if err != nil {
			return b, err
		}
		ip := b.local
		if !listen {
			ip, err = netip.ParseAddr(p.Peer)
		}
		b.addr = netip.AddrPortFrom(ip, addr.Port())
	}
	if err != nil || b.addr.Port() != addr.Port() || b.addr != addr && (!listen || !addr.Addr().IsUnspecified()) {
		return b, errors.New("address does not match local managed profile")
	}
	return b, nil
}

func (a adapter) Dial(ctx context.Context, ep transport.Endpoint, local netip.Addr) (transport.Conn, error) {
	b, err := a.resolve(ep.Options, ep.Addr, false)
	if err != nil {
		return nil, err
	}
	if local.IsValid() && local != b.local {
		return nil, errors.New("profile owns source address")
	}
	if b.device == "" {
		return a.Transport.Dial(ctx, transport.Endpoint{Addr: b.addr}, netip.Addr{})
	}
	d := net.Dialer{LocalAddr: net.TCPAddrFromAddrPort(netip.AddrPortFrom(b.local, 0)), Control: bindDevice(b.device), KeepAlive: 15 * time.Second}
	return d.DialContext(ctx, "tcp", b.addr.String())
}

func (a adapter) Listen(ctx context.Context, c transport.ListenConfig) (transport.Listener, error) {
	b, err := a.resolve(c.Options, c.Addr, true)
	if err != nil {
		return nil, err
	}
	if b.device == "" {
		return a.Transport.Listen(ctx, transport.ListenConfig{Addr: b.addr})
	}
	lc := net.ListenConfig{Control: bindDevice(b.device), KeepAlive: 15 * time.Second}
	l, err := lc.Listen(ctx, "tcp", b.addr.String())
	unit, _ := c.Options["profile"].(string)
	if err != nil && serviceprofile.Fleet() && strings.HasPrefix(unit, "marmot-openvpn@") {
		wait, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		for err != nil {
			select {
			case <-wait.Done():
				return nil, err
			case <-time.After(150 * time.Millisecond):
			}
			l, err = lc.Listen(ctx, "tcp", b.addr.String())
		}
	}
	if err != nil {
		return nil, err
	}
	return listener{l}, nil
}

type listener struct{ net.Listener }

func (l listener) Accept() (transport.Conn, error) { return l.Listener.Accept() }
