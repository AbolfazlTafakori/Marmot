package session

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/transport"
	"marmot/internal/transport/udp"
)

// shapedLink is a drop-tail bottleneck all lanes of a test share: one
// direction, a rate, a propagation delay and a bounded queue.
type shapedLink struct {
	mu    sync.Mutex
	rate  float64 // bytes per second
	delay time.Duration
	limit time.Duration // longest queueing delay before it drops
	busy  time.Time
	out   chan shapedPacket
	drops atomic.Int64
}

type shapedPacket struct {
	at   time.Time
	b    []byte
	send func([]byte)
}

func newShapedLink(t *testing.T) *shapedLink {
	l := &shapedLink{out: make(chan shapedPacket, 1<<16)}
	l.set(4e9, 0)
	t.Cleanup(func() { l.push(nil, nil) })
	go func() {
		for p := range l.out {
			if p.send == nil {
				return
			}
			if d := time.Until(p.at); d > 0 {
				time.Sleep(d)
			}
			p.send(p.b)
		}
	}()
	return l
}

func (l *shapedLink) set(rate float64, delay time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rate, l.delay, l.limit = rate, delay, 100*time.Millisecond
}

func (l *shapedLink) push(b []byte, send func([]byte)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.busy.Before(now) {
		l.busy = now
	}
	if l.busy.Sub(now) > l.limit && send != nil {
		l.drops.Add(1)
		return
	}
	l.busy = l.busy.Add(time.Duration(float64(len(b)) / l.rate * 1e9))
	select {
	case l.out <- shapedPacket{l.busy.Add(l.delay), b, send}:
	default:
		l.drops.Add(1)
	}
}

// relay joins one client lane to server through the two directions.
func (l *shapedLink) relay(t *testing.T, server netip.AddrPort, back *shapedLink) netip.AddrPort {
	t.Helper()
	open := func(c *net.UDPConn, err error) *net.UDPConn {
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetReadBuffer(4 << 20)
		_ = c.SetWriteBuffer(4 << 20)
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	front := open(net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.1:0"))))
	rear := open(net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(server)))
	var client atomic.Pointer[netip.AddrPort]
	go func() {
		buf := make([]byte, 65536)
		for {
			n, from, err := front.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			client.Store(&from)
			l.push(append([]byte(nil), buf[:n]...), func(b []byte) { _, _ = rear.Write(b) })
		}
	}()
	go func() {
		buf := make([]byte, 65536)
		for {
			n, err := rear.Read(buf)
			if err != nil {
				return
			}
			back.push(append([]byte(nil), buf[:n]...), func(b []byte) { _, _ = front.WriteToUDPAddrPort(b, *client.Load()) })
		}
	}()
	return netip.MustParseAddrPort(front.LocalAddr().String())
}

// TestUDPLanesKeepTheirRate loads four paced lanes in one direction, then
// the other, over a path whose delay grew after the lanes were measured.
func TestUDPLanesKeepTheirRate(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("needs real time")
	}
	const mbit = 1e6 / 8
	up, down := newShapedLink(t), newShapedLink(t)
	_, addr, sessions := udpServer(t, versionCaps[2], 0)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cfg := testConnConfig(Initiator)
	cfg.SendBuffer, cfg.ProbeInterval, cfg.DeadAfter = 4<<20, time.Second, 10*time.Second
	dial := func() transport.Conn {
		c, err := udp.Transport{}.Dial(ctx, transport.Endpoint{Addr: up.relay(t, addr, down)}, netip.Addr{})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	a, err := Dial(ctx, DialConfig{Local: idA, LocalID: "a", Peer: "b", PeerKey: idB.PublicKey(),
		Caps: versionCaps[2], Conn: cfg}, dial(), PathMeta{Transport: "udp", Remote: "u0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	for _, name := range []string{"u1", "u2", "u3"} {
		if err := a.Join(ctx, dial(), PathMeta{Transport: "udp", Remote: name}, false); err != nil {
			t.Fatal(err)
		}
	}
	b := <-sessions
	t.Cleanup(func() { _ = b.Close() })
	waitFor(t, func() bool { return len(b.Stats().Paths) == 4 })
	for _, s := range []PeerSession{a, b} {
		s.(*MPSession).SetActiveLanes(4)
	}
	var got atomic.Int64
	sink := func(r io.Reader) {
		buf := make([]byte, 64<<10)
		for {
			n, err := r.Read(buf)
			got.Add(int64(n))
			if err != nil {
				return
			}
		}
	}
	source := func(w io.Writer, stop <-chan struct{}) {
		block := make([]byte, 64<<10)
		for {
			select {
			case <-stop:
				return
			default:
				if _, err := w.Write(block); err != nil {
					return
				}
			}
		}
	}
	var stopMu sync.Mutex
	stop := make(chan struct{})
	current := func() <-chan struct{} { stopMu.Lock(); defer stopMu.Unlock(); return stop }
	go func() {
		for {
			st, h, err := b.AcceptStream(ctx)
			if err != nil {
				return
			}
			_, _ = st.Write([]byte{0})
			go func() {
				defer st.Close()
				if h.TargetPort == 1 {
					source(st, current())
				} else {
					sink(st)
				}
			}()
		}
	}()
	run := func(name string, port uint16, warm, span time.Duration) float64 {
		stopMu.Lock()
		stop = make(chan struct{})
		s := stop
		stopMu.Unlock()
		for range 8 {
			h := testHeader
			h.TargetPort = port
			st, err := a.OpenStream(ctx, h)
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				defer st.Close()
				if port == 1 {
					sink(st)
				} else {
					source(st, s)
				}
			}()
		}
		if os.Getenv("MARMOT_UDP_LAB") == "trace" {
			for i := range int((warm + span) / (500 * time.Millisecond)) {
				n := got.Load()
				time.Sleep(500 * time.Millisecond)
				side := a.(*MPSession)
				if port == 1 {
					side = b.(*MPSession)
				}
				line := ""
				side.mu.Lock()
				for _, p := range side.order {
					line += fmt.Sprintf(" [r=%.0f full=%v lf=%.2f cw=%dK if=%dK rtt=%d min=%d pr=%v]", p.pacer.rate()*8/1e6, p.pacer.full, p.lossFactor, p.cwnd>>10, p.inflight>>10, p.latestRTT.Milliseconds(), p.minRTT.Milliseconds(), !p.probe.since.IsZero())
				}
				side.mu.Unlock()
				t.Logf("%s %d: %.0f Mbit/s%s", name, i, float64(got.Load()-n)*16/1e6, line)
			}
		} else {
			time.Sleep(warm)
		}
		from, at := got.Load(), time.Now()
		time.Sleep(span)
		mbps := float64(got.Load()-from) * 8 / time.Since(at).Seconds() / 1e6
		t.Logf("%-14s %6.1f Mbit/s, drops up %d down %d", name, mbps, up.drops.Load(), down.drops.Load())
		if os.Getenv("MARMOT_UDP_LAB") != "" {
			for i, side := range []PeerSession{a, b} {
				mp := side.(*MPSession)
				mp.mu.Lock()
				for _, p := range mp.paths {
					c := &p.pacer
					t.Logf("  %d/%d rate=%.1f pace=%.2f full=%v phase=%d cwnd=%dK infl=%dK srtt=%v min=%v lf=%.2f lost=%d/%d probing=%v", i, p.id, c.rate()*8/1e6, p.paceRate()*8/1e6, c.full, c.phase,
						p.cwnd>>10, p.inflight>>10, p.srtt.Round(time.Millisecond), p.minRTT.Round(100*time.Microsecond), p.lossFactor, p.pktsLost, p.pktsSent, !p.probe.since.IsZero())
				}
				mp.mu.Unlock()
			}
		}
		close(s)
		time.Sleep(300 * time.Millisecond)
		return mbps
	}
	const link = 100
	run("fast link", 1, time.Second, 2*time.Second)
	up.set(link*mbit, 40*time.Millisecond)
	down.set(link*mbit, 40*time.Millisecond)
	for _, ph := range []struct {
		name string
		port uint16
	}{{"download", 1}, {"upload", 2}, {"download again", 1}, {"upload again", 2}} {
		if r := run(ph.name, ph.port, 2*time.Second, 3*time.Second); r < 0.6*link {
			t.Errorf("%s got %.0f of %d Mbit/s", ph.name, r, link)
		}
	}
}
