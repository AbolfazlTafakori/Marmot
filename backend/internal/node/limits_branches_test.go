package node

import (
	"context"
	"errors"
	"testing"

	"marmot/internal/core"
	"marmot/internal/session"
)

func TestShapedStreamAwaitReply(t *testing.T) {
	want := errors.New("refused")
	s := &shapedStream{Stream: &fakeAwaitStream{awaitFn: func(context.Context) error { return want }}}
	if err := s.AwaitReply(t.Context()); !errors.Is(err, want) {
		t.Fatal(err)
	}
	// Shapers nest: tunnel, service and peer limits wrap one another.
	outer := &shapedStream{Stream: s}
	if err := outer.AwaitReply(t.Context()); !errors.Is(err, want) {
		t.Fatal(err)
	}
	plain := &shapedStream{Stream: struct{ session.Stream }{&fakeAwaitStream{}}}
	if err := plain.AwaitReply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := plain.CloseWrite(); !errors.Is(err, core.ErrHalfCloseUnsupported) {
		t.Fatal(err)
	}
}

func TestShapedStreamRefusesPastItsQuota(t *testing.T) {
	spent := core.NewQuotaCounter(1)
	spent.Charge(1)
	for name, use := range map[string]func(*shapedStream) error{
		"read":     func(s *shapedStream) error { _, err := s.Read(make([]byte, 8)); return err },
		"write":    func(s *shapedStream) error { _, err := s.Write([]byte("x")); return err },
		"datagram": func(s *shapedStream) error { return s.WriteDatagram(make([]byte, 16), []byte("x")) },
	} {
		raw := &fakeAwaitStream{}
		s := &shapedStream{Stream: raw, quota: spent}
		if err := use(s); !errors.Is(err, ErrPeerQuotaExceeded) || !raw.closed.Load() {
			t.Fatal(name, err)
		}
	}
	s := &shapedStream{Stream: &fakeAwaitStream{}}
	if n, err := s.Read(nil); n != 0 || err != nil {
		t.Fatal("empty read", n, err)
	}
	if n, err := s.Write(nil); n != 0 || err != nil {
		t.Fatal("empty write", n, err)
	}
}

func TestPeerTotalBytesWithoutPolicy(t *testing.T) {
	n := newRoutingTestNode(map[core.NodeID]*peerLink{}, map[core.NodeID]int{}, 1)
	s := newOpenPeer("a", 0, nil, nil)
	s.stats.SentOff, s.stats.RecvOff, s.stats.DatagramBytesSent, s.stats.DatagramBytesRecv = 1, 2, 3, 4
	n.links["a"] = linkWithSession(s)
	n.closed["a"] = byteTotals{sent: 10, recv: 20}
	if got := n.peerTotalBytes("a"); got != 40 {
		t.Fatal(got)
	}
}

func (p *openPeer) TunnelID() core.NodeID { return "" }
