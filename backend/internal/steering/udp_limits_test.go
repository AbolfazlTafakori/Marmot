package steering

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/session"
)

// parkedOpener opens streams that carry nothing until closed.
type parkedOpener struct{}

func (parkedOpener) Open(context.Context, Rule, frame.StreamHeader) (session.Stream, error) {
	a, b := net.Pipe()
	go func() { _, _ = io.Copy(io.Discard, b) }()
	return a, nil
}

func testUDPPort(t *testing.T, r Rule, limit int) *udpPort {
	t.Helper()
	sock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &port{s: &Steering{cfg: Config{Opener: parkedOpener{}, UDPIdleTimeout: time.Minute}, log: slog.New(slog.DiscardHandler)},
		quota: core.NewQuotaCounter(0), ctx: ctx, cancel: cancel}
	p.setRule(r)
	u := newUDPPort(p, sock)
	u.limit = limit
	t.Cleanup(func() { cancel(); u.close(); p.wg.Wait() })
	return u
}

func client(i int) netip.AddrPort {
	return netip.AddrPortFrom(netip.AddrFrom4([4]byte{10, 0, byte(i >> 8), byte(i)}), 5000)
}

// Forged sources fill the port, but cannot push out flows in use, and an
// idle flow gives way to a new client.
func TestUDPFlowLimit(t *testing.T) {
	u := testUDPPort(t, Rule{}, 8)
	for i := range 100 {
		u.receive([]byte("x"), client(i))
	}
	if n, d := u.count(), u.dropped.Load(); n != 8 || d != 92 {
		t.Fatalf("flows=%d dropped=%d", n, d)
	}
	u.mu.Lock()
	idle := u.flows[client(3)]
	u.mu.Unlock()
	idle.last.Store(time.Now().Add(-time.Minute).UnixNano())
	u.receive([]byte("x"), client(200))
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.flows[client(200)] == nil || u.flows[client(3)] != nil || len(u.flows) != 8 {
		t.Fatal("idle flow kept its place")
	}
}

// Over its rate a port drops datagrams at once: waiting would hold up the
// socket every other client shares.
func TestUDPRateDoesNotBlockPort(t *testing.T) {
	u := testUDPPort(t, Rule{RateBps: 1000}, 8)
	start := time.Now()
	for range 200 {
		u.receive(make([]byte, 1000), client(1))
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("reader blocked for %v", took)
	}
	if u.dropped.Load() < 100 || u.p.bytesIn.Load() < 60000 {
		t.Fatalf("dropped=%d in=%d", u.dropped.Load(), u.p.bytesIn.Load())
	}
}
