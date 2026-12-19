// Package tun carries one private IPv4 or IPv6 point-to-point link over an authenticated Marmot stream.
package tun

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"regexp"

	"marmot/internal/frame"
)

var validName = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_-]{0,14}$")

// Validate checks device name, point-to-point addresses and packet size.
func Validate(name string, local, peer netip.Addr, mtu int) error {
	if !validName.MatchString(name) || local.BitLen() != peer.BitLen() || local.Is4In6() || peer.Is4In6() || local.Zone() != "" || peer.Zone() != "" || local.Is6() && mtu < 1280 || !local.IsPrivate() || !peer.IsPrivate() || local == peer || mtu < 576 || mtu > 9000 {
		return errors.New("need a distinct private IPv4 or IPv6 pair, valid interface name and MTU 576..9000 (IPv6 minimum 1280)")
	}
	return nil
}

func valid(b []byte, src, dst netip.Addr) bool {
	return packetAllowed(b, src, dst, nil, nil)
}

// Bridge owns both descriptors and joins both pumps on cancellation or EOF.
func Bridge(ctx context.Context, dev, stream io.ReadWriteCloser, local, peer netip.Addr, mtu int) error {
	return BridgeRoutes(ctx, dev, stream, local, peer, mtu, Routes{})
}

// BridgeRoutes applies the configured networks in opposite directions.
func BridgeRoutes(ctx context.Context, dev, stream io.ReadWriteCloser, local, peer netip.Addr, mtu int, routes Routes) error {
	return bridge(ctx, dev, stream, local, peer, mtu, routes, nil)
}

// PacketLink preserves packet boundaries without stream framing.
type PacketLink interface {
	io.ReadWriteCloser
	SendDatagram([]byte) error
	ReceiveDatagram(context.Context) ([]byte, error)
}

// BridgePackets carries IP packets directly in authenticated datagrams.
func BridgePackets(ctx context.Context, dev io.ReadWriteCloser, link PacketLink, local, peer netip.Addr, mtu int, routes Routes) error {
	if local.Is6() {
		if mtu > 1500 {
			_ = dev.Close()
			_ = link.Close()
			return errors.New("IPv6 direct MTU exceeds 1500")
		}
		link = &segmentedLink{PacketLink: link, mtu: mtu}
	}
	return bridge(ctx, dev, link, local, peer, mtu, routes, link)
}

func bridge(ctx context.Context, dev, stream io.ReadWriteCloser, local, peer netip.Addr, mtu int, routes Routes, packets PacketLink) error {
	if err := Validate("tun", local, peer, mtu); err != nil {
		_ = stream.Close()
		_ = dev.Close()
		return err
	}
	done := make(chan error, 2)
	go func() {
		buf := make([]byte, mtu+1)
		scratch := make([]byte, mtu+2)
		for {
			n, err := dev.Read(buf)
			if err != nil {
				done <- err
				return
			}
			if n > mtu || !packetAllowed(buf[:n], local, peer, routes.local, routes.remote) {
				continue
			}
			if packets != nil {
				err = packets.SendDatagram(buf[:n])
			} else {
				err = frame.WriteDatagram(stream, scratch, buf[:n])
			}
			if err != nil {
				done <- err
				return
			}
		}
	}()
	go func() {
		buf := make([]byte, mtu)
		for {
			var n int
			var err error
			if packets != nil {
				var pkt []byte
				pkt, err = packets.ReceiveDatagram(ctx)
				if err == nil && len(pkt) > mtu {
					done <- errors.New("oversized IP datagram")
					return
				}
				n = copy(buf, pkt)
			} else {
				n, err = frame.ReadDatagram(stream, buf)
			}
			if err != nil {
				done <- err
				return
			}
			if !packetAllowed(buf[:n], peer, local, routes.remote, routes.local) {
				done <- errors.New("invalid peer packet")
				return
			}
			m, err := dev.Write(buf[:n])
			if err != nil {
				done <- err
				return
			}
			if m != n {
				done <- io.ErrShortWrite
				return
			}
		}
	}()
	var err error
	remaining := 2
	select {
	case <-ctx.Done():
		err = ctx.Err()
	case err = <-done:
		remaining--
	}
	_ = stream.Close()
	_ = dev.Close()
	for range remaining {
		if other := <-done; err == nil {
			err = other
		}
	}
	return err
}
