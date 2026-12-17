package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"reflect"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/session"
	"marmot/internal/socks5"
)

// exitOpener carries the SOCKS5 inbound's connections to a peer that
// delivers them to their destination (exit mode, ADR-0010), bypassing
// domestic DirectDomains / DirectCIDRs directly when configured.
type exitOpener struct{ n *Node }

// socksError carries the SOCKS reply code chosen for a failure.
type socksError struct {
	rep byte
	err error
}

func (e *socksError) Error() string    { return e.err.Error() }
func (e *socksError) Unwrap() error    { return e.err }
func (e *socksError) SocksReply() byte { return e.rep }

// awaiter is implemented by streams that can wait for the far side's
// answer before any data flows.
type awaiter interface {
	AwaitReply(ctx context.Context) error
}

func (o exitOpener) Connect(ctx context.Context, dst socks5.Addr, client netip.AddrPort) (io.ReadWriteCloser, error) {
	return o.open(ctx, core.ProtoTCP, dst, client)
}

func (o exitOpener) Datagram(ctx context.Context, dst socks5.Addr, client netip.AddrPort) (io.ReadWriteCloser, error) {
	return o.open(ctx, core.ProtoUDP, dst, client)
}

func (o exitOpener) open(ctx context.Context, proto core.Proto, dst socks5.Addr, client netip.AddrPort) (io.ReadWriteCloser, error) {
	o.n.mu.RLock()
	sr := o.n.split
	o.n.mu.RUnlock()

	if sr.isDirectAddr(dst) {
		return o.openDirect(ctx, proto, dst)
	}
	return o.openTunnel(ctx, proto, dst, client)
}

func (o exitOpener) openDirect(ctx context.Context, proto core.Proto, dst socks5.Addr) (io.ReadWriteCloser, error) {
	var d net.Dialer
	network := "tcp"
	if proto == core.ProtoUDP {
		network = "udp"
	}
	c, err := d.DialContext(ctx, network, dst.String())
	if err != nil {
		return nil, &socksError{rep: socks5.RepHostUnreachable, err: err}
	}
	if proto == core.ProtoUDP {
		return &directDatagramStream{conn: c}, nil
	}
	return c, nil
}

type directDatagramStream struct {
	conn net.Conn
}

func (d *directDatagramStream) Read(p []byte) (int, error) {
	if len(p) < 2 {
		return 0, io.ErrShortBuffer
	}
	n, err := d.conn.Read(p[2:])
	if err != nil {
		return 0, err
	}
	p[0] = byte(n >> 8)
	p[1] = byte(n)
	return 2 + n, nil
}

func (d *directDatagramStream) Write(p []byte) (int, error) {
	if len(p) < 2 {
		return 0, io.ErrShortWrite
	}
	n := int(p[0])<<8 | int(p[1])
	if len(p) < 2+n {
		return 0, io.ErrShortWrite
	}
	if _, err := d.conn.Write(p[2 : 2+n]); err != nil {
		return 0, err
	}
	return 2 + n, nil
}

func (d *directDatagramStream) Close() error { return d.conn.Close() }

// openTunnel tries peers in the scheduler's order. A peer that refuses exit by
// policy (or whose traffic quota is exhausted) is skipped; any other answer is
// final, because another exit would reach the same destination the same way.
func (o exitOpener) openTunnel(ctx context.Context, proto core.Proto, dst socks5.Addr, client netip.AddrPort) (io.ReadWriteCloser, error) {
	h := frame.StreamHeader{
		Proto: proto, Class: core.ClassTunneled, TargetPort: dst.Port, Client: client,
		Dest: frame.Destination{IP: dst.IP, Host: dst.Host, Port: dst.Port},
	}
	var lastErr error = &socksError{rep: socks5.RepNetworkUnreachable, err: ErrNoRoute}
	for _, s := range o.n.route(nil, proto, h.Class) {
		if o.n.peerOverQuota(s.Peer()) {
			lastErr = &socksError{rep: socks5.RepNotAllowed, err: fmt.Errorf("peer %s: %w", s.Peer(), ErrPeerQuotaExceeded)}
			continue
		}
		st, err := s.OpenStream(ctx, h)
		if err != nil {
			lastErr = &socksError{rep: socks5.RepGeneralFailure, err: err}
			continue
		}
		a, ok := st.(awaiter)
		if !ok {
			_ = st.Close()
			return nil, errors.New("node: stream cannot report its reply")
		}
		err = a.AwaitReply(ctx)
		if err == nil {
			return o.n.wrapStream(st, s.Peer()), nil
		}
		_ = st.Close()
		var re *session.ReplyError
		if errors.As(err, &re) && re.Code == frame.ReplyDenied {
			lastErr = &socksError{rep: socks5.RepNotAllowed, err: fmt.Errorf("peer %s: %w", s.Peer(), err)}
			continue
		}
		return nil, &socksError{rep: socksReplyFor(err), err: fmt.Errorf("peer %s: %w", s.Peer(), err)}
	}
	return nil, lastErr
}

func socksReplyFor(err error) byte {
	var re *session.ReplyError
	if !errors.As(err, &re) {
		return socks5.RepGeneralFailure
	}
	switch re.Code {
	case frame.ReplyRefused:
		return socks5.RepConnectionRefused
	case frame.ReplyUnreachable:
		return socks5.RepHostUnreachable
	case frame.ReplyDenied:
		return socks5.RepNotAllowed
	default:
		return socks5.RepGeneralFailure
	}
}

// applySOCKS5 starts, keeps or restarts the SOCKS5 inbound and Split-DNS
// listener to match c.
func (n *Node) applySOCKS5(prev, c *config.Config) error {
	n.mu.RLock()
	curSocks, curDNS := n.socks, n.splitDNS
	n.mu.RUnlock()
	if curSocks != nil && prev != nil && reflect.DeepEqual(prev.SOCKS5, c.SOCKS5) &&
		prev.Session.UDPIdleTimeout == c.Session.UDPIdleTimeout {
		return nil
	}
	if curSocks != nil {
		_ = curSocks.Close()
	}
	if curDNS != nil {
		_ = curDNS.Close()
	}
	n.mu.Lock()
	n.socks, n.splitDNS = nil, nil
	n.mu.Unlock()

	var errs []error
	if c.SOCKS5.Enabled {
		listen, err := netip.ParseAddrPort(c.SOCKS5.Listen)
		if err != nil {
			errs = append(errs, fmt.Errorf("socks5.listen: %w", err))
		} else {
			srv, err := socks5.Listen(socks5.Config{
				Listen: listen, Opener: exitOpener{n}, UDPIdleTimeout: c.Session.UDPIdleTimeout.D(),
				Logger: n.log.With("component", "socks5"),
			})
			if err != nil {
				errs = append(errs, err)
			} else {
				n.mu.Lock()
				n.socks = srv
				n.mu.Unlock()
			}
		}
	}

	if c.SOCKS5.SplitDNSListen != "" {
		dnsListen, err := netip.ParseAddrPort(c.SOCKS5.SplitDNSListen)
		if err != nil {
			errs = append(errs, fmt.Errorf("socks5.split_dns_listen: %w", err))
		} else {
			dnsSrv, err := startSplitDNS(n, dnsListen, parseSplitRouting(c.SOCKS5), n.log.With("component", "splitdns"))
			if err != nil {
				errs = append(errs, err)
			} else {
				n.mu.Lock()
				n.splitDNS = dnsSrv
				n.mu.Unlock()
			}
		}
	}
	return errors.Join(errs...)
}
