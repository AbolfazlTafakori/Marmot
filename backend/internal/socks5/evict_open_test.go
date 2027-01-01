package socks5

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

type countingOpener struct{ n atomic.Int64 }

func (*countingOpener) Connect(context.Context, Addr, netip.AddrPort) (io.ReadWriteCloser, error) {
	return nil, io.EOF
}
func (o *countingOpener) Datagram(ctx context.Context, _ Addr, _ netip.AddrPort) (io.ReadWriteCloser, error) {
	o.n.Add(1)
	defer o.n.Add(-1)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestEvictedFlowsStopOpening(t *testing.T) {
	uc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	o := &countingOpener{}
	ctx, end := context.WithCancel(context.Background())
	a := &association{s: &Server{cfg: Config{Opener: o}, log: slog.New(slog.DiscardHandler)}, uc: uc, ctx: ctx, end: end, flows: map[string]*udpFlow{}}
	client := netip.MustParseAddrPort("127.0.0.1:9")
	a.client.Store(&client)
	defer func() { a.close(); a.wg.Wait() }()
	for i := range 4 * maxAssocFlows {
		a.flow(Addr{IP: netip.AddrFrom4([4]byte{198, 51, byte(i >> 8), byte(i)}), Port: 53})
	}
	for end := time.Now().Add(5 * time.Second); o.n.Load() > maxAssocFlows; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d opens still running, %d flows allowed", o.n.Load(), maxAssocFlows)
		}
	}
}
