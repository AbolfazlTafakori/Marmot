package doctor

import (
	"context"
	"crypto/ed25519"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/mesh"
	"marmot/internal/session"
	"marmot/internal/transport"
	_ "marmot/internal/transport/tcp"
	_ "marmot/internal/transport/udp"
)

func TestProbeEndToEnd(t *testing.T) {
	clientID, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	serverID, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	peers, err := session.NewPeerKeys(map[core.NodeID]ed25519.PublicKey{
		"client-1": clientID.PublicKey(),
	})
	if err != nil {
		t.Fatal(err)
	}
	acc, err := session.NewAcceptor(session.AcceptorConfig{
		Local: serverID,
		Peers: peers,
		Caps:  crypto.CapUDP | crypto.CapMultipath | crypto.CapDatagrams,
		Conn: session.ConnConfig{
			SendBuffer:    65536,
			ProbeInterval: 50 * time.Millisecond,
			DeadAfter:     2 * time.Second,
			ResumeTimeout: 5 * time.Second,
		},
		OnSession: func(s session.PeerSession) {
			go func() {
				<-s.Done()
				_ = s.Close()
			}()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = acc.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Start a TCP listener and a masked UDP listener.
	tcpTr, _ := transport.Get("tcp")
	tcpL, err := tcpTr.Listen(ctx, transport.ListenConfig{Addr: netip.MustParseAddrPort("127.0.0.1:0")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tcpL.Close() })

	udpOpts := map[string]any{"mask": "doctor-secret", "pad_max": int64(16)}
	udpTr, _ := transport.Get("udp")
	udpL, err := udpTr.Listen(ctx, transport.ListenConfig{
		Addr:    netip.MustParseAddrPort("127.0.0.1:0"),
		Options: udpOpts,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = udpL.Close() })

	serve := func(l transport.Listener, name string) {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				_ = acc.Handle(ctx, c, session.PathMeta{
					Transport: name,
					Local:     c.LocalAddr().String(),
					Remote:    c.RemoteAddr().String(),
				})
			}()
		}
	}
	go serve(tcpL, "tcp")
	go serve(udpL, "udp")

	results := Probe(ctx, Config{
		Local:         clientID,
		LocalID:       "client-1",
		DialTimeout:   2 * time.Second,
		ProbeDuration: 250 * time.Millisecond,
		ProbeInterval: 50 * time.Millisecond,
	}, []Target{{
		Peer:    "server-1",
		PeerKey: serverID.PublicKey(),
		Candidates: []mesh.Candidate{
			{Transport: "tcp", Remote: netip.MustParseAddrPort(tcpL.Addr().String())},
			{Transport: "udp", Remote: netip.MustParseAddrPort(udpL.Addr().String()), Options: udpOpts},
			{Transport: "nosuch", Remote: netip.MustParseAddrPort("127.0.0.1:1")},
			{Transport: "tcp", Remote: netip.MustParseAddrPort("127.0.0.1:1")},
		},
	}})

	if len(results) != 4 {
		t.Fatalf("expected 4 results, got %d", len(results))
	}
	// Sorted best-first: the 2 OK paths come first.
	for i := range 2 {
		r := results[i]
		if !r.OK || r.Status != "ok" || r.SessionVersion != 2 {
			t.Fatalf("result[%d] not ok: %+v", i, r)
		}
		if r.Transport == "udp" && !r.Datagram {
			t.Fatalf("expected udp datagram=true: %+v", r)
		}
	}
	if results[2].OK || results[3].OK {
		t.Fatalf("expected failures after ok results: %+v", results)
	}
}

func TestClassifyErrors(t *testing.T) {
	r1 := classifyNoiseErr(Result{Transport: "udp"}, crypto.ErrUnknownPeer)
	if r1.Status != "noise_unknown_peer" || r1.Hint == "" {
		t.Fatalf("unexpected classification: %+v", r1)
	}
	r2 := classifyDialErr(Result{Transport: "tls"}, context.DeadlineExceeded)
	if r2.Status != "dial_timeout" || r2.Hint == "" {
		t.Fatalf("unexpected classification: %+v", r2)
	}
}
