package rawip

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"

	"marmot/internal/transport"
	"marmot/internal/transport/udp"
)

func dial(ctx context.Context, name string, ep transport.Endpoint, local netip.Addr) (transport.Conn, error) {
	src, err := sourceFor(ctx, local, ep.Addr.Addr())
	if err != nil {
		return nil, err
	}
	var hello []byte
	desyncTTL := 0
	if name == FakeTCP {
		if sni, e := transport.StringOption(ep.Options, "decoy_sni", ""); e != nil {
			return nil, e
		} else if sni != "" {
			if hello, err = clientHello(sni); err != nil {
				return nil, err
			}
		}
		if desyncTTL, err = desyncOption(ep.Options); err != nil {
			return nil, err
		}
	}
	var sock udp.PacketSocket
	if sh := shapes[name]; sh != nil {
		sock, err = dialShaped(ctx, name, sh, ep.Addr, src)
	} else {
		sock, err = dialFlow(ctx, ep.Addr, src, hello, desyncTTL)
	}
	if err != nil {
		return nil, err
	}
	c, err := udp.DialSocket(sock, ep.Addr, ep.Options)
	if err != nil {
		_ = sock.Close()
		return nil, err
	}
	return c, nil
}

// listen opens one socket per address family, since a raw socket has one.
func listen(ctx context.Context, name string, cfg transport.ListenConfig) (transport.Listener, error) {
	addr := cfg.Addr.Addr().Unmap()
	families := []bool{addr.Is6()}
	var local netip.Addr
	if addr.IsUnspecified() {
		if addr.Is6() {
			families = []bool{false, true}
		}
	} else {
		local = addr
	}
	l := &listener{addr: rawAddr{name, cfg.Addr}, accept: make(chan transport.Conn), done: make(chan struct{})}
	decoy := false
	if name == FakeTCP {
		sni, err := transport.StringOption(cfg.Options, "decoy_sni", "")
		if err != nil {
			return nil, err
		}
		decoy = sni != ""
		guard, err := guardPort(ctx, "tcp", cfg.Addr.String())
		if err != nil {
			return nil, err
		}
		l.guard = guard
	}
	var errs []error
	for _, v6 := range families {
		var sock udp.PacketSocket
		var err error
		if sh := shapes[name]; sh != nil {
			sock, err = listenShaped(ctx, name, sh, v6, local, cfg.Addr.Port(), cfg.Options)
		} else {
			sock, err = listenFlows(ctx, v6, local, cfg.Addr.Port(), decoy)
		}
		if err == nil {
			var part transport.Listener
			if part, err = udp.ListenSocket(sock, cfg.Options); err == nil {
				l.parts = append(l.parts, part)
				continue
			}
			_ = sock.Close()
		}
		errs = append(errs, err)
	}
	// A host without IPv6 still serves IPv4.
	if len(l.parts) == 0 {
		_ = l.Close()
		return nil, errors.Join(errs...)
	}
	for _, part := range l.parts {
		l.wg.Add(1)
		go l.forward(part)
	}
	return l, nil
}

// listener merges the per-family listeners of one port.
type listener struct {
	addr   rawAddr
	guard  net.Listener
	parts  []transport.Listener
	accept chan transport.Conn
	done   chan struct{}
	once   sync.Once
	wg     sync.WaitGroup
}

func (l *listener) forward(part transport.Listener) {
	defer l.wg.Done()
	for {
		c, err := part.Accept()
		if err != nil {
			return
		}
		select {
		case l.accept <- c:
		case <-l.done:
			_ = c.Close()
			return
		}
	}
}

// Accept implements transport.Listener.
func (l *listener) Accept() (transport.Conn, error) {
	select {
	case c := <-l.accept:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Close implements transport.Listener.
func (l *listener) Close() error {
	l.once.Do(func() {
		close(l.done)
		for _, part := range l.parts {
			_ = part.Close()
		}
		if l.guard != nil {
			_ = l.guard.Close()
		}
	})
	l.wg.Wait()
	return nil
}

// Addr implements transport.Listener.
func (l *listener) Addr() net.Addr { return l.addr }

type rawAddr struct {
	name string
	ap   netip.AddrPort
}

func (a rawAddr) Network() string { return a.name }
func (a rawAddr) String() string  { return a.ap.String() }
