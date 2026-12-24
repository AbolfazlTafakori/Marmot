package shabdiz

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/serviceprofile"
)

func TestEntryRestart(t *testing.T) {
	for _, network := range []string{"tcp", "udp"} {
		t.Run(network, func(t *testing.T) {
			entry, err := net.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			var carrier net.Listener
			var udp net.PacketConn
			var addr net.Addr
			if network == "tcp" {
				carrier, err = net.Listen("tcp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				addr = carrier.Addr()
				_ = carrier.Close()
			} else {
				udp, err = net.ListenPacket("udp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				addr = udp.LocalAddr()
				_ = udp.Close()
			}
			p := serviceprofile.Profile{Addr: addr.String(), Peer: entry.LocalAddr().String(), Role: "server", Mode: "shabdiz-" + network}
			_ = entry.Close()
			a, b := identities(t)
			var old []byte
			for range 3 {
				ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
				ready := make(chan struct{})
				done := make(chan error, 1)
				go func() { done <- serve(ctx, p, a, func() { close(ready) }) }()
				select {
				case <-ready:
				case err := <-done:
					cancel()
					t.Fatal(err)
				case <-ctx.Done():
					cancel()
					t.Fatal("startup timeout")
				}
				conn, err := net.DialTimeout(network, p.Addr, time.Second)
				if err != nil {
					cancel()
					t.Fatal(err)
				}
				udpConn, _ := conn.(*net.UDPConn)
				c := channel{Conn: conn, udp: udpConn}
				state, err := c.establish(ctx, b, true)
				if err != nil {
					cancel()
					_ = conn.Close()
					t.Fatal(err)
				}
				if old != nil && state.open(old) != nil {
					cancel()
					_ = conn.Close()
					t.Fatal("accepted previous generation")
				}
				ping, err := state.seal(nil, []byte{2, 0, 0, 0, 0, 0, 0, 0, 0})
				if err != nil {
					cancel()
					_ = conn.Close()
					t.Fatal(err)
				}
				if err = c.write(ping); err != nil {
					cancel()
					_ = conn.Close()
					t.Fatal(err)
				}
				pkt, _, err := c.read(make([]byte, maxFrame+1))
				old = append([]byte(nil), pkt...)
				if err != nil || len(state.open(pkt)) != 17 {
					cancel()
					_ = conn.Close()
					t.Fatal("missing pong", err)
				}
				cancel()
				select {
				case err := <-done:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("stop timeout")
				}
				_ = conn.Close()
			}
		})
	}
}

func TestFlowBoundAndExpiry(t *testing.T) {
	s := session{local: make(map[uint16]endpoint), ids: make(map[netip.AddrPort]uint16)}
	addr := func(i int) netip.AddrPort { return netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(i+1)) }
	for i := range maxFlows {
		if _, ok := s.lookup(addr(i)); !ok {
			t.Fatal("early flow refusal")
		}
	}
	if _, ok := s.lookup(addr(maxFlows)); ok {
		t.Fatal("flow limit exceeded")
	}
	s.expire(time.Now().Add(2 * idle))
	if len(s.ids) != 0 || len(s.local) != 0 {
		t.Fatal("expired flows retained")
	}
	if id, ok := s.lookup(addr(0)); !ok || id <= maxFlows {
		t.Fatal("flow identifier reused")
	}
}

// A client that vanished and comes back must not wait for its old session,
// and a recorded handshake must not end a live one.
func TestClientRestart(t *testing.T) {
	for _, network := range []string{"tcp", "udp"} {
		t.Run(network, func(t *testing.T) {
			t.Parallel()
			free := func() string {
				c, err := net.ListenPacket("udp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = c.Close() }()
				return c.LocalAddr().String()
			}
			p := serviceprofile.Profile{Addr: free(), Peer: free(), Role: "server", Mode: "shabdiz-" + network}
			a, b := identities(t)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			ready, done := make(chan struct{}), make(chan error, 1)
			go func() { done <- serve(ctx, p, a, func() { close(ready) }) }()
			<-ready
			for i := range 3 {
				start := time.Now()
				conn, err := net.Dial(network, p.Addr)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = conn.Close() }() // stays open: the server is not told
				udp, _ := conn.(*net.UDPConn)
				c := channel{Conn: conn, udp: udp}
				if _, err := c.establish(ctx, b, true); err != nil {
					t.Fatal(err)
				}
				if d := time.Since(start); d > 5*time.Second {
					t.Fatalf("connection %d took %v", i, d)
				}
			}
			cancel()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReplayedGreetingIsRefused(t *testing.T) {
	a, b := identities(t)
	h, err := b.handshake(true)
	if err != nil {
		t.Fatal(err)
	}
	offer := propose()
	msg, _, _, err := h.WriteMessage(append(make([]byte, 8), 1), offer[:])
	if err != nil {
		t.Fatal(err)
	}
	c := channel{seen: newReplays()}
	if !isGreeting(msg) || c.greet(a, msg, netip.AddrPort{}) == nil {
		t.Fatal("refused a new handshake")
	}
	if c.greet(a, msg, netip.AddrPort{}) != nil {
		t.Fatal("accepted a recorded handshake")
	}
}
