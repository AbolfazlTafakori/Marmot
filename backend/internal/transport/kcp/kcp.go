// Package kcp adapts KCP over UDP to Marmot's ordered stream contract.
// Session authentication and payload encryption remain in the Noise layer.
package kcp

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"sync/atomic"

	"golang.org/x/crypto/blake2s"

	wire "github.com/xtaci/kcp-go/v5"

	"marmot/internal/socketbuf"
	"marmot/internal/transport"
)

// Name identifies this transport in endpoint configuration.
const Name = "kcp"

// Transport creates ordered streams for authenticated Marmot sessions.
type Transport struct{}

func init() { transport.Register(Transport{}) }

// Name returns the registered identifier.
func (Transport) Name() string { return Name }

// Kind describes the listener socket. Session traffic uses the reliable
// stream, without a second FEC or retransmission layer for datagrams.
func (Transport) Kind() transport.Kind { return transport.Datagram }

// block returns the cipher that hides the KCP header, or nil. It is
// obfuscation: a network that fingerprints KCP's own header sees random
// bytes instead. Marmot's security stays in the Noise layer above.
func block(opts map[string]any) (wire.BlockCrypt, error) {
	secret, err := transport.StringOption(opts, "kcp_obfs", "")
	if err != nil || secret == "" {
		return nil, err
	}
	key := blake2s.Sum256([]byte("marmot-kcp-obfs-v1\x00" + secret))
	return wire.NewSalsa20BlockCrypt(key[:])
}

func shards(opts map[string]any) (int, int, error) {
	enabled, err := transport.BoolOption(opts, "kcp_fec", false)
	if err != nil {
		return 0, 0, err
	}
	if enabled {
		return 10, 3, nil
	}
	return 0, 0, nil
}
func stream(s *wire.UDPSession) (transport.Conn, error) {
	if !s.SetMtu(1200) {
		_ = s.Close()
		return nil, fmt.Errorf("kcp: rejected mtu")
	}
	// UDPSession already splits writes at MSS and buffers partial reads.
	// KCP's own congestion control halves on every loss and is useless on
	// lossy routes, so it is off and conn sizes the window by delay.
	s.SetNoDelay(1, 40, 2, 1)
	s.SetACKNoDelay(true)
	return newConn(s), nil
}

// Dial opens a stream using the requested source address.
func (Transport) Dial(ctx context.Context, ep transport.Endpoint, local netip.Addr) (transport.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, parity, err := shards(ep.Options)
	if err != nil {
		return nil, err
	}
	blk, err := block(ep.Options)
	if err != nil {
		return nil, err
	}
	dst := ep.Addr.Addr().Unmap()
	if !dst.IsValid() || ep.Addr.Port() == 0 {
		return nil, fmt.Errorf("kcp: invalid remote address")
	}
	local = local.Unmap()
	if local.IsValid() && local.Is4() != dst.Is4() {
		return nil, fmt.Errorf("kcp: source family mismatch")
	}
	network := "udp6"
	if dst.Is4() {
		network = "udp4"
	}
	addr := &net.UDPAddr{}
	if local.IsValid() {
		addr = net.UDPAddrFromAddrPort(netip.AddrPortFrom(local, 0))
	}
	var id [4]byte
	if _, err = rand.Read(id[:]); err != nil {
		return nil, err
	}
	lc := net.ListenConfig{Control: transport.FreebindControl}
	pc, err := lc.ListenPacket(ctx, network, addr.String())
	if err != nil {
		return nil, err
	}
	remote := net.UDPAddrFromAddrPort(netip.AddrPortFrom(dst, ep.Addr.Port()))
	s, err := wire.NewConn4(binary.LittleEndian.Uint32(id[:]), remote, blk, data, parity, true, pc)
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		_ = s.Close()
		return nil, err
	}
	if u, ok := pc.(*net.UDPConn); ok {
		socketbuf.TuneLane(u)
	}
	return stream(s)
}

type listener struct {
	*wire.Listener
	closed atomic.Bool
}

func (l *listener) Close() error {
	if l.closed.Swap(true) {
		return nil
	}
	return l.Listener.Close()
}

func (l *listener) Accept() (transport.Conn, error) {
	s, err := l.AcceptKCP()
	if l.closed.Load() {
		if s != nil {
			_ = s.Close()
		}
		return nil, net.ErrClosed
	}
	if err != nil {
		return nil, err
	}
	return stream(s)
}

// Listen creates a listener on the configured local address.
func (Transport) Listen(ctx context.Context, cfg transport.ListenConfig) (transport.Listener, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, parity, err := shards(cfg.Options)
	if err != nil {
		return nil, err
	}
	blk, err := block(cfg.Options)
	if err != nil {
		return nil, err
	}
	l, err := wire.ListenWithOptions(cfg.Addr.String(), blk, data, parity)
	if err != nil {
		return nil, err
	}
	_ = l.Control(func(pc net.PacketConn) error {
		if u, ok := pc.(*net.UDPConn); ok {
			socketbuf.TuneLane(u)
		}
		return nil
	})
	return &listener{Listener: l}, nil
}
