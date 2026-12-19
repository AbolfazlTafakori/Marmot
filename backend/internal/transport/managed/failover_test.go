package managed

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/serviceprofile"
	"marmot/internal/session"
	"marmot/internal/transport"
	"marmot/internal/transport/tcp"
	"marmot/internal/transport/udp"
)

// Terminate both local service sockets on loopback. This exercises the
// Marmot data plane, independently of the external helper processes.
func managedPair(t *testing.T, ctx context.Context, packet bool, acc *session.Acceptor) (transport.Conn, session.PathMeta) {
	t.Helper()
	var base transport.Transport = tcp.Transport{}
	unit := "marmot-carrier@loop"
	var addr string
	if packet {
		base = udp.Transport{}
		unit = "marmot-shabdiz@loop"
		pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr = pc.LocalAddr().String()
		pc.Close()
	} else {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr = l.Addr().String()
		l.Close()
	}
	makeAdapter := func(listen bool) adapter {
		p := serviceprofile.Profile{Addr: "192.0.2.1:443", Peer: addr, Role: "server"}
		if packet {
			p.Mode = "shabdiz-tcp"
			if listen {
				p.Role = "client"
			}
		} else {
			p.Mode = "vision"
			p.ServerName = "example.org"
			p.ID = "a1234567-0000-4040-8040-a12345678901"
			if !listen {
				p.Role = "client"
				p.Addr, p.Peer = p.Peer, p.Addr
			}
		}
		return adapter{base, func(string) (serviceprofile.Profile, error) { return p, nil }}
	}
	ap := netip.MustParseAddrPort(addr)
	opts := map[string]any{"profile": unit}
	l, err := makeAdapter(true).Listen(ctx, transport.ListenConfig{Addr: netip.AddrPortFrom(netip.IPv6Unspecified(), ap.Port()), Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	if l.Addr().String() != addr {
		t.Fatal("escaped loopback")
	}
	meta := session.PathMeta{Transport: makeAdapter(false).Name(), Remote: addr}
	go func() {
		c, e := l.Accept()
		if e == nil {
			_ = acc.Handle(ctx, c, meta)
		}
	}()
	c, err := makeAdapter(false).Dial(ctx, transport.Endpoint{Addr: ap, Options: opts}, netip.Addr{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, meta
}

func TestManagedSessionFailover(t *testing.T) {
	for _, packet := range []bool{false, true} {
		t.Run(map[bool]string{true: "loseUDP", false: "loseTCP"}[packet], func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			a, _ := crypto.GenerateIdentity()
			b, _ := crypto.GenerateIdentity()
			peers, err := session.NewPeerKeys(map[core.NodeID]ed25519.PublicKey{"a": a.PublicKey()})
			if err != nil {
				t.Fatal(err)
			}
			cfg := session.ConnConfig{Role: session.Responder, SendBuffer: 2 << 20, ProbeInterval: 100 * time.Millisecond, DeadAfter: 2 * time.Second, ResumeTimeout: 5 * time.Second, TargetActiveLanes: 2}
			const caps = crypto.CapMultipath | crypto.CapUDP
			remote := make(chan session.PeerSession, 2)
			acc, err := session.NewAcceptor(session.AcceptorConfig{Local: b, Peers: peers, Caps: caps, OnSession: func(s session.PeerSession) { remote <- s }, Conn: cfg})
			if err != nil {
				t.Fatal(err)
			}
			defer acc.Close()
			cfg.Role = session.Initiator
			first, m := managedPair(t, ctx, packet, acc)
			s, err := session.Dial(ctx, session.DialConfig{Local: a, LocalID: "a", Peer: "b", PeerKey: b.PublicKey(), Caps: caps, Conn: cfg}, first, m)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			next, n := managedPair(t, ctx, !packet, acc)
			if err = s.Join(ctx, next, n, false); err != nil {
				t.Fatal(err)
			}
			if len(s.Stats().Paths) != 2 {
				t.Fatal("missing second lane")
			}
			select {
			case r := <-remote:
				go func() {
					st, _, e := r.AcceptStream(ctx)
					if e != nil {
						return
					}
					defer st.Close()
					_, _ = st.Write([]byte{frame.ReplyOK})
					_, _ = io.Copy(st, st)
				}()
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			st, err := s.OpenStream(ctx, frame.StreamHeader{Proto: core.ProtoTCP, Class: core.ClassTunneled, TargetPort: 443, Client: netip.MustParseAddrPort("127.0.0.1:4444")})
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			deadline, _ := ctx.Deadline()
			st.SetReadDeadline(deadline)
			st.SetWriteDeadline(deadline)
			for i := range 3 {
				if i == 1 {
					first.Close()
				}
				if i == 2 {
					repl, rm := managedPair(t, ctx, packet, acc)
					if err = s.Join(ctx, repl, rm, false); err != nil {
						t.Fatal(err)
					}
				}
				msg := bytes.Repeat([]byte{byte(i + 1)}, 32<<10)
				if _, err = st.Write(msg); err != nil {
					t.Fatal(err)
				}
				got := make([]byte, len(msg))
				if _, err = io.ReadFull(st, got); err != nil || !bytes.Equal(got, msg) {
					t.Fatalf("round %d: %v", i, err)
				}
			}
		})
	}
}
