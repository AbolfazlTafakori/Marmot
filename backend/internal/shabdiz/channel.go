package shabdiz

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"time"
)

// A channel is owned by a single profile and one authenticated generation.
// A UDP listener pins its peer only after verifying the first Noise message.
type channel struct {
	net.Conn
	udp          *net.UDPConn
	peer         netip.AddrPort
	first, reply []byte
}

func (c *channel) read(buf []byte) ([]byte, netip.AddrPort, error) {
	if c.udp != nil {
		n, addr, err := c.udp.ReadFromUDPAddrPort(buf)
		return buf[:n], addr, err
	}
	if _, err := io.ReadFull(c.Conn, buf[:2]); err != nil {
		return nil, netip.AddrPort{}, err
	}
	n := int(binary.BigEndian.Uint16(buf))
	if n > maxFrame || n == 0 {
		return nil, netip.AddrPort{}, errors.New("invalid Shabdiz TCP record")
	}
	_, err := io.ReadFull(c.Conn, buf[:n])
	return buf[:n], netip.AddrPort{}, err
}

func (c *channel) write(b []byte) error {
	if err := c.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	if c.udp != nil && c.peer.IsValid() {
		_, err := c.udp.WriteToUDPAddrPort(b, c.peer)
		return err
	}
	if c.udp == nil {
		var hdr [2]byte
		binary.BigEndian.PutUint16(hdr[:], uint16(len(b)))
		if _, err := c.Write(hdr[:]); err != nil {
			return err
		}
	}
	_, err := c.Write(b)
	return err
}

func (c *channel) establish(ctx context.Context, id identity, client bool) (*codec, error) {
	var buf [maxFrame + 1]byte
	if client {
		h, err := id.handshake(true)
		if err != nil {
			return nil, err
		}
		offer := propose()
		prefix := make([]byte, 9)
		prefix[8] = 1
		msg, _, _, err := h.WriteMessage(prefix, offer[:])
		if err != nil {
			return nil, err
		}
		for tries := 0; tries < 6 && ctx.Err() == nil; tries++ {
			if err := c.write(msg); err != nil {
				return nil, err
			}
			if err := c.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
				return nil, err
			}
			for {
				pkt, _, err := c.read(buf[:])
				if err != nil {
					if c.udp != nil && timeout(err) {
						break
					}
					return nil, err
				}
				if len(pkt) != 69 || [8]byte(pkt) != [8]byte{} || pkt[8] != 2 {
					continue
				}
				v, tx, rx, err := h.ReadMessage(nil, pkt[9:])
				if err != nil {
					continue
				}
				params, err := check(v)
				if err != nil || !bytes.Equal(params[1:9], offer[1:9]) {
					return nil, errors.New("invalid Shabdiz reply")
				}
				return newCodec(params, tx, rx)
			}
		}
		return nil, errors.New("timed out during Shabdiz handshake")
	}
	if err := c.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return nil, err
	}
	for ctx.Err() == nil {
		pkt, src, err := c.read(buf[:])
		if err != nil {
			return nil, err
		}
		if len(pkt) != 117 || [8]byte(pkt) != [8]byte{} || pkt[8] != 1 {
			continue
		}
		h, err := id.handshake(false)
		if err != nil {
			return nil, err
		}
		v, _, _, err := h.ReadMessage(nil, pkt[9:])
		if err != nil || !bytes.Equal(id.peer, h.PeerStatic()) {
			continue
		}
		p, err := check(v)
		if err != nil {
			continue
		}
		reply := propose()
		copy(reply[1:9], p[1:9])
		prefix := make([]byte, 9)
		prefix[8] = 2
		msg, rx, tx, err := h.WriteMessage(prefix, reply[:])
		if err != nil {
			return nil, err
		}
		c.peer = src
		c.first, c.reply = bytes.Clone(pkt), msg
		if err := c.write(msg); err != nil {
			return nil, err
		}
		return newCodec(p, tx, rx)
	}
	return nil, ctx.Err()
}

func timeout(err error) bool {
	var e net.Error
	return errors.As(err, &e) && e.Timeout()
}
