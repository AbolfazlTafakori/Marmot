// Package dns carries the udp transport's packets in the shape of DNS
// queries and answers between the two nodes, for networks that let only
// port 53 through (ADR-0025). The nodes talk directly: this is not a tunnel
// through public resolvers.
package dns

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"marmot/internal/socketbuf"
	"marmot/internal/transport"
	"marmot/internal/transport/udp"
)

// Name is the registered transport name.
const Name = "dns"

const (
	header    = 12
	typeNULL  = 10 // RFC 1035: anything at all, up to 65535 octets
	typeOPT   = 41
	optLocal  = 65001 // RFC 6891: local use
	maxPacket = 1500
	maxPeers  = 4096
	peerIdle  = 2 * time.Minute
	nameHost  = 8
)

func init() { transport.Register(Transport{}) }

// Transport is UDP in DNS messages.
//
// Endpoint option: domain (string; default "example.com"), the zone the
// queries name. The udp options mask and pad_max apply as well.
type Transport struct{}

// Name implements transport.Transport.
func (Transport) Name() string { return Name }

// Kind implements transport.Transport.
func (Transport) Kind() transport.Kind { return transport.Datagram }

// Dial implements transport.Transport.
func (Transport) Dial(ctx context.Context, ep transport.Endpoint, local netip.Addr) (transport.Conn, error) {
	zone, err := encodeZone(ep.Options)
	if err != nil {
		return nil, err
	}
	laddr := &net.UDPAddr{}
	if local.IsValid() {
		laddr = net.UDPAddrFromAddrPort(netip.AddrPortFrom(local, 0))
	}
	lc := net.ListenConfig{Control: transport.FreebindControl}
	pc, err := lc.ListenPacket(ctx, "udp", laddr.String())
	if err != nil {
		return nil, fmt.Errorf("dns: bind %v: %w", laddr, err)
	}
	sock := pc.(*net.UDPConn)
	socketbuf.TuneLane(sock)
	c, err := udp.DialSocket(&client{UDPConn: sock, zone: zone}, ep.Addr, ep.Options)
	if err != nil {
		_ = sock.Close()
		return nil, err
	}
	return c, nil
}

// Listen implements transport.Transport.
func (Transport) Listen(ctx context.Context, cfg transport.ListenConfig) (transport.Listener, error) {
	var lc net.ListenConfig
	pc, err := lc.ListenPacket(ctx, "udp", cfg.Addr.String())
	if err != nil {
		return nil, err
	}
	sock := pc.(*net.UDPConn)
	socketbuf.TuneLane(sock)
	l, err := udp.ListenSocket(&server{UDPConn: sock, peers: map[netip.AddrPort]*question{}, swept: time.Now()}, cfg.Options)
	if err != nil {
		_ = sock.Close()
		return nil, err
	}
	return l, nil
}

func encodeZone(opts map[string]any) ([]byte, error) {
	domain, err := transport.StringOption(opts, "domain", "example.com")
	if err != nil {
		return nil, err
	}
	var out []byte
	for _, label := range strings.Split(strings.Trim(domain, "."), ".") {
		if len(label) == 0 || len(label) > 63 || len(out)+len(label) > 200 {
			return nil, fmt.Errorf("dns: invalid domain %q", domain)
		}
		out = append(append(out, byte(len(label))), label...)
	}
	return append(out, 0), nil
}

const hostChars = "abcdefghijklmnopqrstuvwxyz0123456789"

// appendQuery wraps payload in a query. The bytes go in an EDNS option.
func appendQuery(b, zone, payload []byte) []byte {
	b = binary.BigEndian.AppendUint16(b, uint16(rand.Uint32())) //nolint:gosec // a message id, not a secret
	b = append(b, 1, 0, 0, 1, 0, 0, 0, 0, 0, 1)                 // recursion desired, one question, one additional
	b = append(b, nameHost)
	for range nameHost {
		b = append(b, hostChars[rand.IntN(len(hostChars))]) //nolint:gosec // cover name
	}
	b = append(b, zone...)
	b = append(b, 0, typeNULL, 0, 1)
	b = append(b, 0, 0, typeOPT, 0x05, 0xC0, 0, 0, 0, 0) // root, OPT, 1472-byte answers
	b = binary.BigEndian.AppendUint16(b, uint16(len(payload)+4))
	b = binary.BigEndian.AppendUint16(b, optLocal)
	b = binary.BigEndian.AppendUint16(b, uint16(len(payload)))
	return append(b, payload...)
}

var errMalformed = errors.New("dns: malformed message")

// parse splits a message into its question section and what follows it.
func parse(b []byte) (q, rest []byte, err error) {
	if len(b) < header || binary.BigEndian.Uint16(b[4:]) != 1 {
		return nil, nil, errMalformed
	}
	i := header
	for i < len(b) && b[i] != 0 {
		if b[i] > 63 {
			return nil, nil, errMalformed
		}
		i += int(b[i]) + 1
	}
	i += 5 // root label, type, class
	if i > len(b) {
		return nil, nil, errMalformed
	}
	return b[header:i], b[i:], nil
}

func queryPayload(b []byte) (q, payload []byte, err error) {
	q, rest, err := parse(b)
	if err != nil {
		return nil, nil, err
	}
	if b[2]&0x80 != 0 || len(rest) < 15 || rest[2] != typeOPT || binary.BigEndian.Uint16(rest[11:]) != optLocal ||
		int(binary.BigEndian.Uint16(rest[13:])) != len(rest)-15 {
		return nil, nil, errMalformed
	}
	return q, rest[15:], nil
}

// appendAnswer wraps payload in the answer to a query.
func appendAnswer(b []byte, id [2]byte, q, payload []byte) []byte {
	b = append(b, id[0], id[1], 0x81, 0x80, 0, 1, 0, 1, 0, 0, 0, 0)
	b = append(b, q...)
	b = append(b, 0xC0, header, 0, typeNULL, 0, 1, 0, 0, 0, 0)
	b = binary.BigEndian.AppendUint16(b, uint16(len(payload)))
	return append(b, payload...)
}

func answerPayload(b []byte) ([]byte, error) {
	_, rest, err := parse(b)
	if err != nil {
		return nil, err
	}
	if b[2]&0x80 == 0 || len(rest) < 12 || rest[0] != 0xC0 || rest[3] != typeNULL ||
		int(binary.BigEndian.Uint16(rest[10:])) != len(rest)-12 {
		return nil, errMalformed
	}
	return rest[12:], nil
}

// client sends queries and reads answers.
type client struct {
	*net.UDPConn
	zone []byte
}

func (c *client) ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error) {
	var buf [maxPacket]byte
	for {
		n, from, err := c.UDPConn.ReadFromUDPAddrPort(buf[:])
		if err != nil {
			return 0, from, err
		}
		if p, err := answerPayload(buf[:n]); err == nil {
			return copy(b, p), from, nil
		}
	}
}

func (c *client) WriteToUDPAddrPort(b []byte, to netip.AddrPort) (int, error) {
	var buf [maxPacket]byte
	if _, err := c.UDPConn.WriteToUDPAddrPort(appendQuery(buf[:0], c.zone, b), to); err != nil {
		return 0, err
	}
	return len(b), nil
}

// question is the last query of a peer, which our answers belong to.
type question struct {
	id   [2]byte
	q    []byte
	used time.Time
}

type server struct {
	*net.UDPConn
	mu    sync.Mutex
	peers map[netip.AddrPort]*question
	swept time.Time
}

func (s *server) ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error) {
	var buf [maxPacket]byte
	for {
		n, from, err := s.UDPConn.ReadFromUDPAddrPort(buf[:])
		if err != nil {
			return 0, from, err
		}
		q, p, err := queryPayload(buf[:n])
		if err != nil {
			continue
		}
		if s.remember(from, [2]byte(buf[:2]), q) {
			return copy(b, p), from, nil
		}
	}
}

func (s *server) remember(from netip.AddrPort, id [2]byte, q []byte) bool {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.Sub(s.swept) > peerIdle/6 {
		s.swept = now
		for k, v := range s.peers {
			if now.Sub(v.used) > peerIdle {
				delete(s.peers, k)
			}
		}
	}
	p := s.peers[from]
	if p == nil {
		if len(s.peers) >= maxPeers {
			return false
		}
		p = &question{}
		s.peers[from] = p
	}
	p.id, p.q, p.used = id, append(p.q[:0], q...), now
	return true
}

func (s *server) WriteToUDPAddrPort(b []byte, to netip.AddrPort) (int, error) {
	var buf [maxPacket]byte
	s.mu.Lock()
	p := s.peers[to]
	if p == nil {
		// The udp listener unmaps addresses; the socket reports them mapped.
		p = s.peers[netip.AddrPortFrom(netip.AddrFrom16(to.Addr().As16()), to.Port())]
	}
	if p == nil {
		s.mu.Unlock()
		return 0, errors.New("dns: no query to answer")
	}
	out := appendAnswer(buf[:0], p.id, p.q, b)
	s.mu.Unlock()
	if _, err := s.UDPConn.WriteToUDPAddrPort(out, to); err != nil {
		return 0, err
	}
	return len(b), nil
}
