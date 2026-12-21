package shabdiz

import (
	"context"
	"net"
	"os"
	"strings"
	"time"

	"marmot/internal/serviceprofile"
	"marmot/internal/socketbuf"
)

// Run owns one managed profile. Ready signals successful local setup,
// not connectivity to the peer. Remote failures start a fresh generation.
func Run(ctx context.Context, name string, p serviceprofile.Profile, ready func()) error {
	if err := p.Validate(name); err != nil {
		return err
	}
	root, err := os.OpenRoot(serviceprofile.Credentials(name))
	if err != nil {
		return err
	}
	id, err := readIdentity(root)
	_ = root.Close()
	if err != nil {
		return err
	}
	return serve(ctx, p, id, ready)
}

func serve(ctx context.Context, p serviceprofile.Profile, id identity, ready func()) error {
	network := strings.TrimPrefix(p.Mode, "shabdiz-")
	target, err := net.ResolveUDPAddr("udp", p.Peer)
	if err != nil {
		return err
	}
	client := p.Role == "client"
	var entry, outer *net.UDPConn
	var listener net.Listener
	if !client {
		entry, err = net.ListenUDP("udp", target)
		if err != nil {
			return err
		}
		socketbuf.TuneReceive(entry, true)
		defer func() { _ = entry.Close() }()
		if network == "tcp" {
			listener, err = net.Listen(network, p.Addr)
			if err != nil {
				return err
			}
			defer func() { _ = listener.Close() }()
			stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
			defer stop()
		} else {
			addr, err := net.ResolveUDPAddr(network, p.Addr)
			if err != nil {
				return err
			}
			outer, err = net.ListenUDP(network, addr)
			if err != nil {
				return err
			}
			defer func() { _ = outer.Close() }()
		}
	}
	ready()
	delay := 250 * time.Millisecond
	for ctx.Err() == nil {
		var conn net.Conn
		switch {
		case client:
			d := net.Dialer{Timeout: 5 * time.Second}
			conn, err = d.DialContext(ctx, network, p.Addr)
		case listener != nil:
			conn, err = listener.Accept()
			if err != nil && ctx.Err() == nil {
				return err
			}
		default:
			conn = outer
		}
		if err == nil {
			udp, _ := conn.(*net.UDPConn)
			if udp != nil {
				socketbuf.TuneReceive(udp, true)
			}
			ch := &channel{Conn: conn, udp: udp}
			stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
			codec, e := ch.establish(ctx, id, client)
			if e == nil {
				delay = 250 * time.Millisecond
				s := session{ch: ch, codec: codec, entry: entry, target: target}
				s.run(ctx)
			}
			stop()
			if outer == nil {
				_ = conn.Close()
			}
		}
		if client {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(delay):
			}
			delay = min(5*time.Second, 2*delay)
		}
	}
	return nil
}
