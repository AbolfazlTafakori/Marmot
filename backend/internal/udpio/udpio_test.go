package udpio

import (
	"bytes"
	"errors"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"
)

func listen(t testing.TB, network, addr string) *net.UDPConn {
	t.Helper()
	a, err := net.ResolveUDPAddr(network, addr)
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.ListenUDP(network, a)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetReadBuffer(4 << 20)
	return c
}

// Sizes mix equal runs, a short tail, a lone jumbo and an empty datagram:
// boundaries, order and the sender must survive segmentation and merging.
func TestBatchRoundTrip(t *testing.T) {
	for _, tc := range []struct{ name, network, addr string }{
		{"v4", "udp4", "127.0.0.1:0"}, {"v6", "udp6", "[::1]:0"}, {"dual", "udp", ":0"},
	} {
		for _, coalesce := range []bool{false, true} {
			t.Run(tc.name, func(t *testing.T) {
				from, to := listen(t, tc.network, tc.addr), listen(t, tc.network, tc.addr)
				r, err := NewReader(to, coalesce)
				if err != nil {
					t.Fatal(err)
				}
				w, err := NewWriter(from)
				if err != nil {
					t.Fatal(err)
				}
				dst := netip.MustParseAddrPort(to.LocalAddr().String())
				src := from.LocalAddr().(*net.UDPAddr).AddrPort()
				if tc.name == "dual" {
					dst = netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), dst.Port())
				}
				var sizes []int
				for range 70 {
					sizes = append(sizes, 1200)
				}
				sizes = append(sizes, 300, 1200, 1200, 7, 1, 60000, 0, 9, 9, 9)
				want := make([][]byte, len(sizes))
				for i, n := range sizes {
					want[i] = bytes.Repeat([]byte{byte(i + 1)}, n)
				}
				for round := range 3 {
					if err := w.Write(want, dst); err != nil {
						t.Fatal(err)
					}
					_ = to.SetReadDeadline(time.Now().Add(5 * time.Second))
					for i := 0; i < len(want); {
						pkts, err := r.Read()
						if err != nil {
							t.Fatalf("round %d after %d: %v", round, i, err)
						}
						for _, p := range pkts {
							if !bytes.Equal(p.Data, want[i]) {
								t.Fatalf("round %d datagram %d: %d bytes, want %d", round, i, len(p.Data), len(want[i]))
							}
							if p.From.Port() != src.Port() || !p.From.Addr().IsValid() {
								t.Fatalf("sender %v, want port %d", p.From, src.Port())
							}
							i++
						}
					}
				}
			})
		}
	}
}

func TestConnReader(t *testing.T) {
	srv := listen(t, "udp4", "127.0.0.1:0")
	c, err := net.DialUDP("udp4", nil, srv.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r, err := NewConnReader(c)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	if err := r.Read(func([]byte) error { return nil }); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("deadline", err)
	}
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	for _, n := range []int{60000, 0, 5} {
		msg := bytes.Repeat([]byte{3}, n)
		if _, err := srv.WriteToUDP(msg, c.LocalAddr().(*net.UDPAddr)); err != nil {
			t.Fatal(err)
		}
		if err := r.Read(func(b []byte) error {
			if !bytes.Equal(b, msg) {
				t.Errorf("got %d bytes, want %d", len(b), n)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	go func() { time.Sleep(20 * time.Millisecond); _ = c.Close() }()
	_ = c.SetReadDeadline(time.Time{})
	if err := r.Read(func([]byte) error { return nil }); !errors.Is(err, net.ErrClosed) {
		t.Fatal("close", err)
	}
}

func BenchmarkSend(b *testing.B) {
	from, to := listen(b, "udp4", "127.0.0.1:0"), listen(b, "udp4", "127.0.0.1:0")
	dst := netip.MustParseAddrPort(to.LocalAddr().String())
	pkts := make([][]byte, 32)
	for i := range pkts {
		pkts[i] = make([]byte, 1200)
	}
	b.Run("single", func(b *testing.B) {
		b.SetBytes(32 * 1200)
		for b.Loop() {
			for _, p := range pkts {
				_, _ = from.WriteToUDPAddrPort(p, dst)
			}
		}
	})
	b.Run("batch", func(b *testing.B) {
		w, err := NewWriter(from)
		if err != nil {
			b.Fatal(err)
		}
		b.SetBytes(32 * 1200)
		for b.Loop() {
			_ = w.Write(pkts, dst)
		}
	})
}
