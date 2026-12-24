package shabdiz

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"sync"
	"time"

	"marmot/internal/socketbuf"
)

const maxFlows = 4096
const idle = time.Minute

// quiet is how long the peer must have been silent before a new handshake
// replaces its session. A peer that lives sends something every 5 seconds,
// but one that restarted repeats its handshake every 2.
const quiet = 1500 * time.Millisecond

// dead is two missed keepalives and some: the peer is gone.
const dead = 12 * time.Second

type endpoint struct {
	addr netip.AddrPort
	seen time.Time
}
type session struct {
	ch *channel
	id identity
	*codec
	entry   *net.UDPConn
	target  *net.UDPAddr
	wg      sync.WaitGroup
	writeMu sync.Mutex
	buffer  [maxFrame]byte
	mu      sync.Mutex
	local   map[uint16]endpoint
	ids     map[netip.AddrPort]uint16
	next    uint16
	sockets map[uint16]*net.UDPConn
	cancel  context.CancelFunc
}

func (s *session) send(b []byte) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	frame, err := s.seal(s.buffer[:], b)
	if err != nil || s.ch.write(frame) != nil {
		s.cancel()
	}
}

func (s *session) run(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	s.cancel = cancel
	s.local = make(map[uint16]endpoint)
	s.ids = make(map[netip.AddrPort]uint16)
	s.sockets = make(map[uint16]*net.UDPConn)
	if s.entry != nil {
		_ = s.entry.SetReadDeadline(time.Time{})
		s.wg.Go(func() { s.readLocal(ctx, s.entry, 0) })
	}
	s.wg.Go(func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				_ = s.ch.SetReadDeadline(time.Now())
				if s.entry != nil {
					_ = s.entry.SetReadDeadline(time.Now())
				}
				return
			case t := <-ticker.C:
				s.expire(t)
				s.send(binary.BigEndian.AppendUint64([]byte{2}, uint64(t.UnixMicro())))
			}
		}
	})
	s.receive(ctx)
	cancel()
	s.mu.Lock()
	for _, sock := range s.sockets {
		_ = sock.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *session) receive(ctx context.Context) {
	var buf [maxFrame + 1]byte
	heard := time.Now()
	for ctx.Err() == nil {
		if s.ch.SetReadDeadline(time.Now().Add(dead)) != nil {
			return
		}
		for ctx.Err() == nil {
			pkt, src, err := s.ch.read(buf[:])
			if err != nil {
				return
			}
			if s.ch.peer.IsValid() && isGreeting(pkt) && !bytes.Equal(pkt, s.ch.first) {
				if time.Since(heard) > quiet {
					if s.ch.next = s.ch.greet(s.id, pkt, src); s.ch.next != nil {
						return
					}
				}
				continue
			}
			if s.ch.peer.IsValid() && src != s.ch.peer {
				continue
			}
			if s.ch.peer.IsValid() && bytes.Equal(pkt, s.ch.first) {
				s.writeMu.Lock()
				err = s.ch.write(s.ch.reply)
				s.writeMu.Unlock()
				if err != nil {
					return
				}
				continue
			}
			data := s.open(pkt)
			if len(data) == 0 {
				continue
			}
			heard = time.Now()
			switch data[0] {
			case 1:
				if len(data) >= 3 && len(data) <= 3+s.mtu {
					s.deliver(ctx, binary.BigEndian.Uint16(data[1:]), data[3:])
				}
			case 2:
				if len(data) >= 9 {
					data[0] = 3
					s.send(binary.BigEndian.AppendUint64(data[:9], uint64(time.Now().UnixMicro())))
				}
			case 9:
				if len(data) >= 5 {
					data[0] = 10
					s.send(data[:5])
				}
			}
			break
		}
	}
}

func (s *session) expire(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, e := range s.local {
		if now.Sub(e.seen) > idle {
			delete(s.local, id)
			delete(s.ids, e.addr)
		}
	}
}

// Never reuse a local identifier within the same generation.
func (s *session) lookup(src netip.AddrPort) (uint16, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.ids[src]
	if !ok {
		if len(s.ids) >= maxFlows {
			return 0, false
		}
		if s.next == 65535 {
			s.cancel()
			return 0, false
		}
		s.next++
		id = s.next
		s.ids[src] = id
	}
	s.local[id] = endpoint{src, time.Now()}
	return id, true
}

func (s *session) readLocal(ctx context.Context, sock *net.UDPConn, id uint16) {
	var buf [payloadLimit + 4]byte
	buf[0] = 1
	for ctx.Err() == nil {
		n, src, err := sock.ReadFromUDPAddrPort(buf[3:])
		if err != nil {
			if sock == s.entry {
				s.cancel()
			}
			return
		}
		if n > s.mtu {
			continue
		}
		if sock == s.entry {
			var ok bool
			id, ok = s.lookup(src)
			if !ok {
				continue
			}
		} else {
			_ = sock.SetReadDeadline(time.Now().Add(idle))
		}
		binary.BigEndian.PutUint16(buf[1:], id)
		s.send(buf[:3+n])
	}
}

// The remote flow number never supplies a network address.
func (s *session) deliver(ctx context.Context, id uint16, b []byte) {
	s.mu.Lock()
	if s.entry != nil {
		e, ok := s.local[id]
		if ok {
			e.seen = time.Now()
			s.local[id] = e
		}
		s.mu.Unlock()
		if ok {
			_, _ = s.entry.WriteToUDPAddrPort(b, e.addr)
		}
		return
	}
	sock := s.sockets[id]
	if sock == nil && len(s.sockets) < maxFlows {
		var err error
		sock, err = net.DialUDP("udp", nil, s.target)
		if err == nil {
			socketbuf.TuneReceive(sock, false)
			s.sockets[id] = sock
			s.wg.Go(func() {
				s.readLocal(ctx, sock, id)
				_ = sock.Close()
				s.mu.Lock()
				delete(s.sockets, id)
				s.mu.Unlock()
			})
		}
	}
	s.mu.Unlock()
	if sock != nil {
		_ = sock.SetReadDeadline(time.Now().Add(idle))
		_, _ = sock.Write(b)
	}
}
