package socks5

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"testing"
)

// One client naming ever new destinations must not grow an association
// without limit.
func TestAssociationFlowsAreBounded(t *testing.T) {
	uc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, end := context.WithCancel(context.Background())
	s := &Server{cfg: Config{Opener: silentOpener{}}, log: slog.New(slog.DiscardHandler)}
	a := &association{s: s, uc: uc, ctx: ctx, end: end, flows: map[string]*udpFlow{}}
	client := netip.MustParseAddrPort("127.0.0.1:9")
	a.client.Store(&client)
	defer func() { a.close(); a.wg.Wait() }()
	const limit = maxAssocFlows
	for i := range limit + 200 {
		a.mu.Lock()
		n := len(a.flows)
		a.mu.Unlock()
		if n > limit {
			t.Fatalf("%d flows after %d destinations", n, i)
		}
		if a.flow(Addr{IP: netip.AddrFrom4([4]byte{198, 51, byte(i >> 8), byte(i)}), Port: 53}) == nil {
			t.Fatal("new destination refused")
		}
	}
}

// silentOpener never answers, so every flow stays open while it is asked.
type silentOpener struct{}

func (silentOpener) Connect(context.Context, Addr, netip.AddrPort) (io.ReadWriteCloser, error) {
	return nil, errors.New("not used")
}

func (silentOpener) Datagram(ctx context.Context, _ Addr, _ netip.AddrPort) (io.ReadWriteCloser, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
