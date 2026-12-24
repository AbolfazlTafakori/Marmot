package session

import (
	"context"
	"io"
	"net/netip"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"marmot/internal/transport"
	"marmot/internal/transport/tcp"
	"marmot/internal/transport/udp"
)

var totalMu sync.Mutex

// TestUDPLaneLab measures one bulk download and a small request beside it
// over a real udp or tcp lane. Shape the loopback interface with tc before it runs
// to measure a long or lossy path. It reports numbers and judges none.
func TestUDPLaneLab(t *testing.T) {
	if os.Getenv("MARMOT_UDP_LAB") == "" {
		t.Skip("set MARMOT_UDP_LAB=1 on an isolated Linux host")
	}
	var tr transport.Transport = udp.Transport{}
	if os.Getenv("MARMOT_LANE") == "tcp" {
		tr = tcp.Transport{}
	}
	_, addr, sessions := laneServer(t, tr, versionCaps[2], 0)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := tr.Dial(ctx, transport.Endpoint{Addr: addr}, netip.Addr{})
	if err != nil {
		t.Fatal(err)
	}
	a, err := Dial(ctx, DialConfig{Local: idA, LocalID: "a", Peer: "b", PeerKey: idB.PublicKey(),
		Caps: versionCaps[2], Conn: testConnConfig(Initiator)}, c, PathMeta{Transport: tr.Name()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b := <-sessions
	defer b.Close()
	go func() {
		for {
			st, h, err := b.AcceptStream(ctx)
			if err != nil {
				return
			}
			_, _ = st.Write([]byte{0})
			go func() {
				if h.TargetPort != 1 {
					_, _ = io.Copy(st, st)
					return
				}
				block := make([]byte, 64<<10)
				for {
					if _, err := st.Write(block); err != nil {
						return
					}
				}
			}()
		}
	}()
	if os.Getenv("MARMOT_UDP_LAB") == "trace" {
		go func() {
			mp := b.(*MPSession)
			for ctx.Err() == nil {
				time.Sleep(250 * time.Millisecond)
				mp.mu.Lock()
				for _, p := range mp.paths {
					c := &p.pacer
					t.Logf("TRACE rate=%.0fMbps full=%v phase=%d cwnd=%dK inflight=%dK srtt=%v min=%v lf=%.2f lost=%d limited=%v sent=%d", c.rate()*8/1e6, c.full, c.phase, p.cwnd>>10, p.inflight>>10,
						p.srtt.Round(time.Millisecond), p.minRTT.Round(time.Millisecond), p.lossFactor, p.pktsLost, c.limited, p.pktsSent)
				}
				mp.mu.Unlock()
			}
		}()
	}
	open := func(port uint16) Stream {
		h := testHeader
		h.TargetPort = port
		st, err := a.OpenStream(ctx, h)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	var total int64
	const warm, span = 3 * time.Second, 6 * time.Second
	start := time.Now()
	done := make(chan struct{})
	for range 4 { // several flows, so one stream's window is not the limit
		bulk := open(1)
		go func() {
			buf := make([]byte, 64<<10)
			var n int64
			for time.Since(start) < warm+span {
				k, err := bulk.Read(buf)
				if err != nil {
					break
				}
				if time.Since(start) > warm {
					n += int64(k)
				}
			}
			totalMu.Lock()
			total += n
			totalMu.Unlock()
			done <- struct{}{}
		}()
	}
	ping := open(2)
	var rtts []time.Duration
	msg := make([]byte, 64)
	for time.Since(start) < warm+span {
		at := time.Now()
		if _, err := ping.Write(msg); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(ping, msg); err != nil {
			t.Fatal(err)
		}
		if time.Since(start) > warm {
			rtts = append(rtts, time.Since(at))
		}
		time.Sleep(20 * time.Millisecond)
	}
	for range 4 {
		<-done
	}
	slices.Sort(rtts)
	t.Logf("LAB %.0f Mbps, request p50=%v p95=%v", float64(total)*8/span.Seconds()/1e6,
		rtts[len(rtts)/2].Round(100*time.Microsecond), rtts[len(rtts)*95/100].Round(100*time.Microsecond))
}
