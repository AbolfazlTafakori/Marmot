package shabdiz

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/flynn/noise"
)

// A channel is owned by a single profile and one authenticated generation.
// A UDP listener pins its peer only after verifying the first Noise message.
type channel struct {
	net.Conn
	udp          *net.UDPConn
	peer         netip.AddrPort
	first, reply []byte
	records      *bufio.Reader // of a TCP connection
	next         *greeting     // a handshake that arrived during the last session
	seen         *replays
}

// greeting is a verified first message waiting for its answer.
type greeting struct {
	from   netip.AddrPort
	raw    []byte
	state  *noise.HandshakeState
	params parameters
}

// replays remembers the first messages that were accepted. Noise IK lets
// anyone who recorded one send it again.
type replays struct {
	mu   sync.Mutex
	seen map[[32]byte]struct{}
	ring [1024][32]byte
	at   int
}

func newReplays() *replays { return &replays{seen: map[[32]byte]struct{}{}} }

// add reports whether raw is new.
func (r *replays) add(raw []byte) bool {
	if r == nil {
		return true
	}
	h := sha256.Sum256(raw)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.seen[h]; ok {
		return false
	}
	delete(r.seen, r.ring[r.at])
	r.seen[h], r.ring[r.at] = struct{}{}, h
	r.at = (r.at + 1) % len(r.ring)
	return true
}

func isGreeting(pkt []byte) bool {
	return len(pkt) == 117 && [8]byte(pkt) == [8]byte{} && pkt[8] == 1
}

// greet verifies a first message, nil if it is not a new one of our peer.
func (c *channel) greet(id identity, pkt []byte, from netip.AddrPort) *greeting {
	h, err := id.handshake(false)
	if err != nil {
		return nil
	}
	v, _, _, err := h.ReadMessage(nil, pkt[9:])
	if err != nil || !bytes.Equal(id.peer, h.PeerStatic()) {
		return nil
	}
	p, err := check(v)
	if err != nil || !c.seen.add(pkt) {
		return nil
	}
	return &greeting{from: from, raw: bytes.Clone(pkt), state: h, params: p}
}

// answer completes the handshake and pins the peer.
func (c *channel) answer(g *greeting) (*codec, error) {
	reply := propose()
	copy(reply[1:9], g.params[1:9])
	prefix := make([]byte, 9)
	prefix[8] = 2
	msg, rx, tx, err := g.state.WriteMessage(prefix, reply[:])
	if err != nil {
		return nil, err
	}
	c.peer, c.first, c.reply = g.from, g.raw, msg
	if err := c.write(msg); err != nil {
		return nil, err
	}
	return newCodec(g.params, tx, rx)
}

func (c *channel) read(buf []byte) ([]byte, netip.AddrPort, error) {
	if c.udp != nil {
		n, addr, err := c.udp.ReadFromUDPAddrPort(buf)
		return buf[:n], addr, err
	}
	if c.records == nil {
		c.records = bufio.NewReaderSize(c.Conn, 64<<10)
	}
	if _, err := io.ReadFull(c.records, buf[:2]); err != nil {
		return nil, netip.AddrPort{}, err
	}
	n := int(binary.BigEndian.Uint16(buf))
	if n > maxFrame || n == 0 {
		return nil, netip.AddrPort{}, errors.New("invalid Shabdiz TCP record")
	}
	_, err := io.ReadFull(c.records, buf[:n])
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
		record := net.Buffers{hdr[:], b}
		_, err := record.WriteTo(c.Conn)
		return err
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
	if g := c.next; g != nil {
		c.next = nil
		return c.answer(g)
	}
	if err := c.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return nil, err
	}
	for ctx.Err() == nil {
		pkt, src, err := c.read(buf[:])
		if err != nil {
			return nil, err
		}
		if !isGreeting(pkt) {
			continue
		}
		if g := c.greet(id, pkt, src); g != nil {
			return c.answer(g)
		}
	}
	return nil, ctx.Err()
}

func timeout(err error) bool {
	var e net.Error
	return errors.As(err, &e) && e.Timeout()
}
