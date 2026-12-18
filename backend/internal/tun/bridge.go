// Package tun carries one private IPv4 point-to-point link over an authenticated Marmot stream.
package tun

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"regexp"

	"marmot/internal/frame"
)

var validName = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_-]{0,14}$")

// Validate checks device name, point-to-point addresses and packet size.
func Validate(name string, local, peer netip.Addr, mtu int) error {
	if !validName.MatchString(name) || !local.Is4() || !peer.Is4() || !local.IsPrivate() || !peer.IsPrivate() || local == peer || mtu < 576 || mtu > 9000 {
		return errors.New("need a distinct private IPv4 pair, valid interface name and MTU 576..9000")
	}
	return nil
}

func valid(b []byte, src, dst netip.Addr) bool {
	if len(b) < 20 || b[0]>>4 != 4 || b[0]&15 < 5 || int(b[0]&15)*4 > len(b) || int(binary.BigEndian.Uint16(b[2:4])) != len(b) {
		return false
	}
	return netip.AddrFrom4([4]byte(b[12:16])) == src && netip.AddrFrom4([4]byte(b[16:20])) == dst
}

// Bridge owns both descriptors and joins both pumps on cancellation or EOF.
func Bridge(ctx context.Context, dev, stream io.ReadWriteCloser, local, peer netip.Addr, mtu int) error {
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
			if n > mtu || !valid(buf[:n], local, peer) {
				continue
			}
			if err := frame.WriteDatagram(stream, scratch, buf[:n]); err != nil {
				done <- err
				return
			}
		}
	}()
	go func() {
		buf := make([]byte, mtu)
		for {
			n, err := frame.ReadDatagram(stream, buf)
			if err != nil {
				done <- err
				return
			}
			if !valid(buf[:n], peer, local) {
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
