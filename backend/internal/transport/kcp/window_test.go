package kcp

import (
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/transport"
)

// wan carries one client over a path with a rate, a delay, a queue and loss.
type wan struct {
	rate  float64 // bytes per second
	delay time.Duration
	loss  float64
}

type wanPacket struct {
	at time.Time
	b  []byte
}

func (w wan) pipe(t *testing.T, send func([]byte)) func([]byte) {
	q := make(chan wanPacket, 1<<15)
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		for {
			select {
			case p := <-q:
				time.Sleep(time.Until(p.at))
				send(p.b)
			case <-done:
				return
			}
		}
	}()
	var busy time.Time
	return func(b []byte) { // one caller
		now := time.Now()
		if busy.Before(now) {
			busy = now
		}
		if rand.Float64() < w.loss || busy.Sub(now) > 500*time.Millisecond {
			return
		}
		busy = busy.Add(time.Duration(float64(len(b)) / w.rate * 1e9))
		select {
		case q <- wanPacket{busy.Add(w.delay), append([]byte(nil), b...)}:
		default:
		}
	}
}

func (w wan) relay(t *testing.T, server netip.AddrPort) netip.AddrPort {
	front, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.1:0")))
	if err != nil {
		t.Fatal(err)
	}
	rear, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(server))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = front.Close(); _ = rear.Close() })
	_ = front.SetReadBuffer(4 << 20)
	_ = rear.SetReadBuffer(4 << 20)
	var client atomic.Pointer[netip.AddrPort]
	up := w.pipe(t, func(b []byte) { _, _ = rear.Write(b) })
	down := w.pipe(t, func(b []byte) { _, _ = front.WriteToUDPAddrPort(b, *client.Load()) })
	go func() {
		b := make([]byte, 2048)
		for {
			n, from, err := front.ReadFromUDPAddrPort(b)
			if err != nil {
				return
			}
			client.Store(&from)
			up(b[:n])
		}
	}()
	go func() {
		b := make([]byte, 2048)
		for {
			n, err := rear.Read(b)
			if err != nil {
				return
			}
			down(b[:n])
		}
	}()
	return front.LocalAddr().(*net.UDPAddr).AddrPort()
}

// TestWindowFillsLongLossyPath expects well over half of a 100 Mbit/s path of 80 ms
// with loss, and no long queue in front of it. A fixed window of 128
// packets gave 15 Mbit/s here.
func TestWindowFillsLongLossyPath(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("needs real time")
	}
	for loss, want := range map[float64]float64{0: 60, 0.01: 35} { // Mbit/s
		// The path is simulated in real time, so a busy host slows it down.
		// The code is at fault only if it never gets there.
		ok := false
		for try := 0; try < 3 && !ok; try++ {
			mbps, worst := fillPath(t, loss)
			ok = mbps >= want && worst <= 250
		}
		if !ok {
			t.Errorf("loss %.0f%%: never %.0f Mbit/s with a round trip below 250 ms", loss*100, want)
		}
	}
}

// fillPath sends over the simulated path for a few seconds and returns the
// rate in Mbit/s and the longest round trip in milliseconds.
func fillPath(t *testing.T, loss float64) (mbps float64, worst int32) {
	t.Helper()
	w := wan{rate: 100e6 / 8, delay: 40 * time.Millisecond, loss: loss}
	l, err := Transport{}.Listen(t.Context(), transport.ListenConfig{Addr: netip.MustParseAddrPort("127.0.0.1:0")})
	if err != nil {
		t.Fatal(err)
	}
	c, err := Transport{}.Dial(t.Context(), transport.Endpoint{Addr: w.relay(t, l.Addr().(*net.UDPAddr).AddrPort())}, netip.Addr{})
	if err != nil {
		t.Fatal(err)
	}
	var got atomic.Int64
	var wg sync.WaitGroup
	wg.Go(func() {
		s, err := l.Accept()
		if err != nil {
			return
		}
		b := make([]byte, 64<<10)
		for {
			n, err := s.Read(b)
			got.Add(int64(n))
			if err != nil {
				_ = s.Close()
				return
			}
		}
	})
	stop := make(chan struct{})
	wg.Go(func() {
		b := make([]byte, 16<<10)
		for {
			select {
			case <-stop:
				return
			default:
				if _, err := c.Write(b); err != nil {
					return
				}
			}
		}
	})
	time.Sleep(3 * time.Second)
	from, start := got.Load(), time.Now()
	for time.Since(start) < 4*time.Second {
		worst = max(worst, c.(*conn).GetSRTT())
		time.Sleep(20 * time.Millisecond)
	}
	mbps = float64(got.Load()-from) * 8 / time.Since(start).Seconds() / 1e6
	t.Logf("loss %.0f%%: %.0f Mbit/s, worst round trip %d ms, window %d", loss*100, mbps, worst, c.(*conn).current.Load())
	close(stop)
	_ = c.Close()
	_ = l.Close()
	wg.Wait()
	return mbps, worst
}

var _ io.ReadWriteCloser = (*conn)(nil)
