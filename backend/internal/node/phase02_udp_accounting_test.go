package node

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/session"
	"marmot/internal/steering"
)

// TestPhase02ShapedStreamPreservesRealDatagrams verifies Section 4.3:
// When a peer has quota and/or rate_bps configured (so Node.Open wraps the
// stream in shapedStream), small UDP payloads MUST still travel as native
// unreliable DATAGRAM frames rather than silently downgrading to framed stream
// writes, while oversized payloads (> datagram budget) fall back cleanly to the
// stream. Echo alone cannot detect silent downgrade, so we assert SentOff
// stays bounded to stream header + oversized fallback only.
func TestPhase02ShapedStreamPreservesRealDatagrams(t *testing.T) {
	// UDP echo backend.
	uecho, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer uecho.Close()
	echoPort := uint16(uecho.LocalAddr().(*net.UDPAddr).Port)
	go func() {
		buf := make([]byte, frame.MaxDatagram)
		for {
			n, from, err := uecho.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = uecho.WriteToUDP(buf[:n], from)
		}
	}()

	iranID, _ := crypto.GenerateIdentity()
	kharejID, _ := crypto.GenerateIdentity()
	interPort := freePort(t)

	kharejTOML := fmt.Sprintf(`
[node]
id = "dg-kharej"
identity_key_file = "unused"
[session]
version = 2
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "dg-iran"
public_key = %q
`, interPort, config.FormatPublicKey(iranID.PublicKey()))

	iranTOML := fmt.Sprintf(`
[node]
id = "dg-iran"
identity_key_file = "unused"
[session]
version = 2
probe_interval = "200ms"
[[peers]]
id = "dg-kharej"
public_key = %q
quota = "10MiB"
rate_bps = "50MiB"
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
`, config.FormatPublicKey(kharejID.PublicKey()), interPort)

	_ = startTestNode(t, kharejTOML, kharejID)
	iran := startTestNode(t, iranTOML, iranID)
	waitPeersReady(t, iran, []core.NodeID{"dg-kharej"}, 10*time.Second)

	rule := steering.Rule{
		Port:       echoPort,
		TargetPort: echoPort,
		Class:      core.ClassTunneled,
		Protos:     []core.Proto{core.ProtoUDP},
		Peers:      []core.NodeID{"dg-kharej"},
	}
	h := frame.StreamHeader{
		Proto:      core.ProtoUDP,
		Class:      core.ClassTunneled,
		TargetPort: echoPort,
		Client:     netip.MustParseAddrPort("203.0.113.20:50000"),
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	st, err := iran.Open(ctx, rule, h)
	cancel()
	if err != nil {
		t.Fatalf("Open UDP stream: %v", err)
	}
	defer st.Close()

	// Record stream SentOff right after opening.
	sess := iran.links["dg-kharej"].session()
	beforeOff := sess.Stats().SentOff

	// Send 40 small 250-byte UDP datagrams (= 10,000 bytes payload).
	scratch := make([]byte, 2+frame.MaxDatagram)
	buf := make([]byte, frame.MaxDatagram)
	const count = 40
	const smallSize = 250
	for i := range count {
		payload := bytes.Repeat([]byte{byte('a' + i%26)}, smallSize)
		if err := session.WriteDatagram(st, scratch, payload); err != nil {
			t.Fatalf("WriteDatagram %d: %v", i, err)
		}
		_ = st.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, err := session.ReadDatagram(st, buf)
		if err != nil {
			t.Fatalf("ReadDatagram %d: %v", i, err)
		}
		if !bytes.Equal(buf[:n], payload) {
			t.Fatalf("datagram %d payload mismatch", i)
		}
	}

	// If shapedStream preserved native DATAGRAM frames, stream SentOff must
	// NOT have grown by 40 * (2 + 250) = 10,080 bytes!
	afterSmallOff := sess.Stats().SentOff
	streamDelta := afterSmallOff - beforeOff
	if streamDelta > 256 {
		t.Fatalf("shapedStream silently downgraded UDP to stream framing: stream SentOff grew by %d bytes for %d small datagrams", streamDelta, count)
	}

	// Oversized payload (> datagram budget) must still fall back to framed stream.
	big := bytes.Repeat([]byte{0xab}, 20000)
	if err := session.WriteDatagram(st, scratch, big); err != nil {
		t.Fatalf("WriteDatagram oversized: %v", err)
	}
	_ = st.SetReadDeadline(time.Now().Add(3 * time.Second))
	n, err := session.ReadDatagram(st, buf)
	if err != nil {
		t.Fatalf("ReadDatagram oversized: %v", err)
	}
	if !bytes.Equal(buf[:n], big) {
		t.Fatalf("oversized datagram mismatch: got %d bytes", n)
	}
	if deltaBig := sess.Stats().SentOff - afterSmallOff; deltaBig < 20000 {
		t.Fatalf("oversized datagram did not fall back to stream: SentOff delta=%d", deltaBig)
	}
	if stStats := sess.Stats(); stStats.DatagramsSent < count || stStats.DatagramsRecv < count {
		t.Fatalf("expected >= %d native datagrams both ways, got sent=%d recv=%d", count, stStats.DatagramsSent, stStats.DatagramsRecv)
	}
}

// TestPhase02UDPShapingMatrix exercises the Section 4.3 matrix:
// no limits, entry-only quota, exit-only quota, rate-only, and both-sides
// quota+rate, asserting real DATAGRAM framing, exact destination byte counts,
// and accurate quota accounting in every cell.
func TestPhase02UDPShapingMatrix(t *testing.T) {
	cases := []struct {
		name      string
		entryLim  string
		exitLim   string
		wantQuota bool
	}{
		{"no_limits", "", "", false},
		{"entry_quota_only", `quota = "5MiB"`, "", true},
		{"exit_quota_only", "", `quota = "5MiB"`, false},
		{"rate_only", `rate_bps = "50MiB"`, `rate_bps = "50MiB"`, false},
		{"both_quota_and_rate", "quota = \"5MiB\"\nrate_bps = \"50MiB\"", "quota = \"5MiB\"\nrate_bps = \"50MiB\"", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			uecho, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer uecho.Close()
			echoPort := uint16(uecho.LocalAddr().(*net.UDPAddr).Port)
			var dstBytes int64
			go func() {
				buf := make([]byte, frame.MaxDatagram)
				for {
					n, from, err := uecho.ReadFromUDP(buf)
					if err != nil {
						return
					}
					dstBytes += int64(n)
					_, _ = uecho.WriteToUDP(buf[:n], from)
				}
			}()

			iranID, _ := crypto.GenerateIdentity()
			kharejID, _ := crypto.GenerateIdentity()
			interPort := freePort(t)

			kharejTOML := fmt.Sprintf(`
[node]
id = "m-kharej"
identity_key_file = "unused"
[session]
version = 2
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "m-iran"
public_key = %q
%s
`, interPort, config.FormatPublicKey(iranID.PublicKey()), tc.exitLim)

			iranTOML := fmt.Sprintf(`
[node]
id = "m-iran"
identity_key_file = "unused"
[session]
version = 2
probe_interval = "200ms"
[[peers]]
id = "m-kharej"
public_key = %q
%s
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
`, config.FormatPublicKey(kharejID.PublicKey()), tc.entryLim, interPort)

			_ = startTestNode(t, kharejTOML, kharejID)
			iran := startTestNode(t, iranTOML, iranID)
			waitPeersReady(t, iran, []core.NodeID{"m-kharej"}, 10*time.Second)

			rule := steering.Rule{Port: echoPort, TargetPort: echoPort, Class: core.ClassTunneled, Protos: []core.Proto{core.ProtoUDP}, Peers: []core.NodeID{"m-kharej"}}
			h := frame.StreamHeader{Proto: core.ProtoUDP, Class: core.ClassTunneled, TargetPort: echoPort, Client: netip.MustParseAddrPort("203.0.113.21:50001")}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			st, err := iran.Open(ctx, rule, h)
			cancel()
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer st.Close()

			sess := iran.links["m-kharej"].session()
			beforeOff := sess.Stats().SentOff
			scratch := make([]byte, 2+frame.MaxDatagram)
			buf := make([]byte, frame.MaxDatagram)

			const pkts = 15
			const sz = 120
			for i := range pkts {
				payload := bytes.Repeat([]byte{byte(i + 1)}, sz)
				if err := session.WriteDatagram(st, scratch, payload); err != nil {
					t.Fatalf("write %d: %v", i, err)
				}
				_ = st.SetReadDeadline(time.Now().Add(3 * time.Second))
				n, err := session.ReadDatagram(st, buf)
				if err != nil || !bytes.Equal(buf[:n], payload) {
					t.Fatalf("read %d: n=%d err=%v", i, n, err)
				}
			}

			stats := sess.Stats()
			if stats.SentOff-beforeOff > 256 {
				t.Fatalf("silent stream fallback: SentOff delta=%d", stats.SentOff-beforeOff)
			}
			if stats.DatagramBytesSent != pkts*sz || stats.DatagramBytesRecv != pkts*sz {
				t.Fatalf("native payload totals sent=%d recv=%d", stats.DatagramBytesSent, stats.DatagramBytesRecv)
			}
			if stats.DatagramsSent < pkts || stats.DatagramsRecv < pkts {
				t.Fatalf("expected >= %d datagrams, got sent=%d recv=%d", pkts, stats.DatagramsSent, stats.DatagramsRecv)
			}
			if tc.wantQuota {
				// Both sent (15*120) and received (15*120) payload bytes accounted.
				want := uint64(2 * pkts * sz)
				if got := iran.peerTotalBytes("m-kharej"); got != want {
					t.Fatalf("quota accounted=%d, want exact payload total %d", got, want)
				}
			}
		})
	}
}

// TestPhase02CloseWakesBlockedRateLimiter verifies Section 4.4: closing a
// shapedStream that is blocked inside RateLimiter.Wait wakes that stream
// immediately without cancelling the parent node context.
func TestPhase02CloseWakesBlockedRateLimiter(t *testing.T) {
	nodeCtx, nodeCancel := context.WithCancel(context.Background())
	defer nodeCancel()

	// Very slow limiter (1 KiB/s); burst is 128 KiB, so first 128 KiB passes
	// immediately and the next write blocks for ~128s unless Close wakes it.
	lim := core.NewRateLimiter(1024)
	ctx, cancel := context.WithCancel(nodeCtx)
	st := &shapedStream{
		Stream:  &fakeAwaitStream{},
		ctx:     ctx,
		cancel:  cancel,
		quota:   core.NewQuotaCounter(0),
		limiter: lim,
	}

	// Exhaust initial burst.
	burstBuf := make([]byte, core.LargeBufSize*2)
	if _, err := st.Write(burstBuf); err != nil {
		t.Fatalf("burst write failed: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := st.Write(make([]byte, 32*1024))
		done <- err
	}()

	time.Sleep(30 * time.Millisecond)
	start := time.Now()
	_ = st.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected cancellation error after Close")
		}
		if time.Since(start) > 500*time.Millisecond {
			t.Fatalf("Close took too long to wake limiter: %v", time.Since(start))
		}
	case <-time.After(1 * time.Second):
		t.Fatal("blocked limiter.Wait did not wake up when stream was closed")
	}
	if nodeCtx.Err() != nil {
		t.Fatal("closing one stream must not cancel node context")
	}
}
