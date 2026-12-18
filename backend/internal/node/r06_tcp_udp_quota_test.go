package node

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/session"
	"marmot/internal/steering"
)

// TestR06TCPEndToEndMatrix proves R06.1 end-to-end over real Node instances:
// dead backend refusal, server-first banner delivery, CloseWrite half-close
// with a 256 KiB response, and exact SHA-256 + byte-count verification both
// with and without quota shaping.
func TestR06TCPEndToEndMatrix(t *testing.T) {
	for _, withQuota := range []bool{false, true} {
		name := "no_quota"
		if withQuota {
			name = "with_quota"
		}
		t.Run(name, func(t *testing.T) {
			runR06TCPMatrix(t, withQuota)
		})
	}
}

func runR06TCPMatrix(t *testing.T, withQuota bool) {
	// 1) Server-first backend: writes a 64-byte banner immediately before reading.
	banner := bytes.Repeat([]byte("MARMOT-SERVER-FIRST-BANNER-01234"), 2) // 64 bytes
	sfLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sfLn.Close() })
	var sfRecvBytes atomic.Int64
	go func() {
		for {
			c, err := sfLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = conn.Write(banner)
				buf := make([]byte, 128)
				n, _ := conn.Read(buf)
				sfRecvBytes.Add(int64(n))
				_, _ = conn.Write(buf[:n])
			}(c)
		}
	}()
	sfPort := uint16(sfLn.Addr().(*net.TCPAddr).Port)

	// 2) Half-close backend: reads until client CloseWrite (EOF), then sends 256 KiB.
	largeResp := make([]byte, 256*1024)
	for i := range largeResp {
		largeResp[i] = byte((i*31 + 17) & 0xff)
	}
	wantRespHash := sha256.Sum256(largeResp)
	var hcBackendRecv atomic.Int64
	hcLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hcLn.Close() })
	go func() {
		for {
			c, err := hcLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				req, err := io.ReadAll(conn)
				if err != nil {
					return
				}
				hcBackendRecv.Add(int64(len(req)))
				_, _ = conn.Write(largeResp)
			}(c)
		}
	}()
	hcPort := uint16(hcLn.Addr().(*net.TCPAddr).Port)

	// 3) Dead backend port (unbound).
	deadPort := freePort(t)

	entryID, _ := crypto.GenerateIdentity()
	exitID, _ := crypto.GenerateIdentity()
	interPort := freePort(t)
	sfUserPort := freePort(t)
	hcUserPort := freePort(t)
	deadUserPort := freePort(t)

	quotaLine := ""
	if withQuota {
		quotaLine = `quota = "10MiB"`
	}

	exitTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "exit-r06"
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "entry-r06"
public_key = %q
[[tunnels]]
id = "tun-r06"
name = "R06 TCP Matrix"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-r06"
  role = "entry"
  [[tunnels.services]]
  id = "s-sf"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
  [[tunnels.services]]
  id = "s-hc"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
  [[tunnels.services]]
  id = "s-dead"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, interPort, config.FormatPublicKey(entryID.PublicKey()),
		freePort(t), sfPort,
		freePort(t), hcPort,
		freePort(t), deadPort)

	entryTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "entry-r06"
role = "hybrid"
identity_key_file = "unused"
[[peers]]
id = "exit-r06"
%[3]s
public_key = %[1]q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
[[tunnels]]
id = "tun-r06"
name = "R06 TCP Matrix"
mode = "relay"
  [tunnels.policy]
  %s
  [[tunnels.members]]
  peer_id = "exit-r06"
  role = "exit"
  %[3]s
  [[tunnels.services]]
  id = "s-sf"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
  [[tunnels.services]]
  id = "s-hc"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
  [[tunnels.services]]
  id = "s-dead"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(exitID.PublicKey()), interPort, quotaLine,
		sfUserPort, sfPort,
		hcUserPort, hcPort,
		deadUserPort, deadPort)

	nExit := startTestNode(t, exitTOML, exitID)
	nEntry := startTestNode(t, entryTOML, entryID)
	_ = nExit
	waitPhase06(t, 5*time.Second, func() bool {
		for _, ts := range nEntry.Tunnels() {
			if ts.ID == "tun-r06" && ts.State == TunnelStateReady {
				return true
			}
		}
		return false
	})

	// Case A: Server-first delivery without client sending first.
	c1, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", sfUserPort), 3*time.Second)
	if err != nil {
		t.Fatalf("dial server-first: %v", err)
	}
	_ = c1.SetDeadline(time.Now().Add(5 * time.Second))
	gotBanner := make([]byte, len(banner))
	if _, err := io.ReadFull(c1, gotBanner); err != nil {
		t.Fatalf("read server-first banner: %v", err)
	}
	if !bytes.Equal(gotBanner, banner) {
		t.Fatalf("server-first banner mismatch")
	}
	reply := []byte("client-ack-r06")
	if _, err := c1.Write(reply); err != nil {
		t.Fatalf("write reply: %v", err)
	}
	gotAck := make([]byte, len(reply))
	if _, err := io.ReadFull(c1, gotAck); err != nil {
		t.Fatalf("read echoed ack: %v", err)
	}
	if !bytes.Equal(gotAck, reply) {
		t.Fatalf("echoed ack mismatch: got %q", gotAck)
	}
	_ = c1.Close()
	if sfRecvBytes.Load() != int64(len(reply)) {
		t.Fatalf("server-first backend recv bytes = %d, want %d", sfRecvBytes.Load(), len(reply))
	}

	// Case B: CloseWrite half-close followed by 256 KiB response.
	c2, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", hcUserPort), 3*time.Second)
	if err != nil {
		t.Fatalf("dial half-close: %v", err)
	}
	_ = c2.SetDeadline(time.Now().Add(10 * time.Second))
	reqPayload := bytes.Repeat([]byte("REQ-HALFCLOSE-"), 500) // 7000 bytes
	if _, err := c2.Write(reqPayload); err != nil {
		t.Fatalf("write half-close req: %v", err)
	}
	if err := c2.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatalf("CloseWrite: %v", err)
	}
	gotLarge, err := io.ReadAll(c2)
	_ = c2.Close()
	if err != nil {
		t.Fatalf("read 256 KiB after CloseWrite: %v", err)
	}
	if len(gotLarge) != len(largeResp) {
		t.Fatalf("large response len = %d, want %d", len(gotLarge), len(largeResp))
	}
	if sha256.Sum256(gotLarge) != wantRespHash {
		t.Fatal("large response SHA-256 mismatch")
	}
	if hcBackendRecv.Load() != int64(len(reqPayload)) {
		t.Fatalf("half-close backend recv = %d, want %d", hcBackendRecv.Load(), len(reqPayload))
	}

	{
		want := uint64(sfRecvBytes.Load() + hcBackendRecv.Load() + int64(len(gotLarge)+len(gotBanner)+len(gotAck)))
		tr := nEntry.tunnels["tun-r06"]
		for scope, q := range map[string]*core.QuotaCounter{"peer": nEntry.policies["exit-r06"].quota, "member": tr.memberQuotas["exit-r06"], "tunnel": tr.quota} {
			if got := q.Used(); got != want {
				t.Fatalf("%s accounting=%d endpoint bytes=%d", scope, got, want)
			}
		}
		t.Logf("TCP endpoint and all three quota counters agree on %d bytes", want)
	}
	// Case C: Dead backend fails promptly without hanging.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	st, err := nEntry.Open(ctx, steering.Rule{
		TunnelID:   "tun-r06",
		Peers:      []core.NodeID{"exit-r06"},
		TargetPort: deadPort,
	}, frame.StreamHeader{
		Proto:      core.ProtoTCP,
		Class:      core.ClassTunneled,
		TargetPort: deadPort,
		Client:     netip.MustParseAddrPort("127.0.0.1:4444"),
	})
	if st != nil {
		_ = st.Close()
	}
	if err == nil {
		t.Fatal("expected dead backend Open to fail")
	}
}

// TestR06UDPSequencedFlowsZeroCrossTalk proves R06.2: two concurrent UDP flows
// carrying explicit flowID + sequence numbers arrive intact at the destination
// and return to the exact originating flow with zero cross-flow contamination.
func TestR06UDPSequencedFlowsZeroCrossTalk(t *testing.T) {
	var destBytes atomic.Uint64
	var destPkts [2]atomic.Int64
	uecho, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = uecho.Close() })
	echoPort := uint16(uecho.LocalAddr().(*net.UDPAddr).Port)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, from, err := uecho.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if n >= 8 {
				fid := binary.BigEndian.Uint32(buf[:4])
				if fid < 2 {
					destBytes.Add(uint64(n))
					destPkts[fid].Add(1)
				}
			}
			_, _ = uecho.WriteToUDP(buf[:n], from)
		}
	}()

	entryID, _ := crypto.GenerateIdentity()
	exitID, _ := crypto.GenerateIdentity()
	interPort := freePort(t)

	exitTOML := fmt.Sprintf(`
[node]
id = "exit-udp-r06"
identity_key_file = "unused"
[session]
version = 2
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "entry-udp-r06"
public_key = %q
`, interPort, config.FormatPublicKey(entryID.PublicKey()))

	entryTOML := fmt.Sprintf(`
[node]
id = "entry-udp-r06"
identity_key_file = "unused"
[session]
version = 2
[[peers]]
id = "exit-udp-r06"
quota = "10MiB"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d]
`, config.FormatPublicKey(exitID.PublicKey()), interPort)

	_ = startTestNode(t, exitTOML, exitID)
	nEntry := startTestNode(t, entryTOML, entryID)
	waitPeersReady(t, nEntry, []core.NodeID{"exit-udp-r06"}, 10*time.Second)

	const perFlow = 30
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for flowID := uint32(0); flowID < 2; flowID++ {
		wg.Add(1)
		go func(fid uint32) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			st, err := nEntry.Open(ctx, steering.Rule{
				Port:       echoPort,
				TargetPort: echoPort,
				Class:      core.ClassTunneled,
				Protos:     []core.Proto{core.ProtoUDP},
				Peers:      []core.NodeID{"exit-udp-r06"},
			}, frame.StreamHeader{
				Proto:      core.ProtoUDP,
				Class:      core.ClassTunneled,
				TargetPort: echoPort,
				Client:     netip.MustParseAddrPort(fmt.Sprintf("203.0.113.%d:5100%d", fid+1, fid)),
			})
			cancel()
			if err != nil {
				errs <- fmt.Errorf("flow %d open: %w", fid, err)
				return
			}
			defer st.Close()
			scratch := make([]byte, 2+frame.MaxDatagram)
			rbuf := make([]byte, frame.MaxDatagram)
			for seq := uint32(0); seq < perFlow; seq++ {
				pkt := make([]byte, 64)
				binary.BigEndian.PutUint32(pkt[0:4], fid)
				binary.BigEndian.PutUint32(pkt[4:8], seq)
				for k := 8; k < len(pkt); k++ {
					pkt[k] = byte((fid*13 + seq*7 + uint32(k)) & 0xff)
				}
				if err := session.WriteDatagram(st, scratch, pkt); err != nil {
					errs <- fmt.Errorf("flow %d seq %d write: %w", fid, seq, err)
					return
				}
				_ = st.SetReadDeadline(time.Now().Add(3 * time.Second))
				n, err := session.ReadDatagram(st, rbuf)
				if err != nil {
					errs <- fmt.Errorf("flow %d seq %d read: %w", fid, seq, err)
					return
				}
				if n != len(pkt) || !bytes.Equal(rbuf[:n], pkt) {
					errs <- fmt.Errorf("flow %d seq %d mismatch/cross-talk (got fid=%d seq=%d)",
						fid, seq, binary.BigEndian.Uint32(rbuf[:4]), binary.BigEndian.Uint32(rbuf[4:8]))
					return
				}
			}
		}(flowID)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
	if got, want := nEntry.peerTotalBytes("exit-udp-r06"), 2*destBytes.Load(); got != want {
		t.Fatalf("UDP quota=%d echo payload=%d", got, want)
	} else {
		t.Logf("UDP quota and endpoint agree on %d bytes", got)
	}
	for fid := range 2 {
		if got := destPkts[fid].Load(); got != perFlow {
			t.Fatalf("destination observed %d packets for flow %d, want %d", got, fid, perFlow)
		}
	}
}

// shortWriteMockStream implements session.Stream with controllable short writes.
type shortWriteMockStream struct {
	maxPerWrite int
	writeErr    error
	written     int
}

func (m *shortWriteMockStream) Read([]byte) (int, error)         { return 0, io.EOF }
func (m *shortWriteMockStream) Close() error                     { return nil }
func (m *shortWriteMockStream) LocalAddr() net.Addr              { return nil }
func (m *shortWriteMockStream) RemoteAddr() net.Addr             { return nil }
func (m *shortWriteMockStream) SetDeadline(time.Time) error      { return nil }
func (m *shortWriteMockStream) SetReadDeadline(time.Time) error  { return nil }
func (m *shortWriteMockStream) SetWriteDeadline(time.Time) error { return nil }
func (m *shortWriteMockStream) ID() uint32                       { return 1 }
func (m *shortWriteMockStream) Write(p []byte) (int, error) {
	if m.writeErr != nil {
		return 0, m.writeErr
	}
	n := len(p)
	if m.maxPerWrite > 0 && n > m.maxPerWrite {
		n = m.maxPerWrite
	}
	m.written += n
	return n, nil
}

// TestR06ShortWriteRollbackAndMultiCapQuota proves R06.3:
//  1. A short write (n < len(p)) commits ONLY n bytes and refunds len(p)-n.
//  2. A multi-cap stack (outer tunnel cap + inner member cap) rolls back the
//     outer reservation to 0 when the inner cap rejects.
//  3. Live SetLimit expansion unblocks subsequent writes.
func TestR06ShortWriteRollbackAndMultiCapQuota(t *testing.T) {
	mock := &shortWriteMockStream{maxPerWrite: 40}
	outerQ := core.NewQuotaCounter(200)
	innerQ := core.NewQuotaCounter(100)

	inner := &shapedStream{Stream: mock, ctx: context.Background(), quota: innerQ}
	outer := &shapedStream{Stream: inner, ctx: context.Background(), quota: outerQ}

	// Write 90 bytes: inner allows 90, mock short-writes 40 -> both counters MUST commit 40 (not 90!).
	n, err := outer.Write(make([]byte, 90))
	if err != nil || n != 40 {
		t.Fatalf("short write got (%d, %v), want (40, nil)", n, err)
	}
	if outerQ.Used() != 40 || innerQ.Used() != 40 {
		t.Fatalf("after short write: outer=%d inner=%d, want 40/40", outerQ.Used(), innerQ.Used())
	}

	// Write 70 bytes: outer has 160 left (reserves 70), inner only has 60 left -> inner rejects!
	// Outer MUST roll back its 70-byte reservation so outerQ.Used() stays 40.
	n, err = outer.Write(make([]byte, 70))
	if !errors.Is(err, ErrPeerQuotaExceeded) || n != 0 {
		t.Fatalf("expected inner quota rejection, got (%d, %v)", n, err)
	}
	if outerQ.Used() != 40 || innerQ.Used() != 40 {
		t.Fatalf("outer quota was NOT rolled back on inner rejection: outer=%d inner=%d, want 40/40",
			outerQ.Used(), innerQ.Used())
	}

	// Live SetLimit on innerQ unblocks writing another 40 bytes.
	innerQ.SetLimit(200)
	n, err = outer.Write(make([]byte, 40))
	if err != nil || n != 40 {
		t.Fatalf("post-SetLimit write got (%d, %v), want (40, nil)", n, err)
	}
	if outerQ.Used() != 80 || innerQ.Used() != 80 {
		t.Fatalf("after SetLimit write: outer=%d inner=%d, want 80/80", outerQ.Used(), innerQ.Used())
	}
}

type gatedRead struct {
	shortWriteMockStream
	ready   chan struct{}
	release chan struct{}
}

func (g *gatedRead) Read(b []byte) (int, error) {
	g.ready <- struct{}{}
	<-g.release
	return copy(b, "12345678"), io.EOF
}

func TestR06ConcurrentReadHierarchy(t *testing.T) {
	raw := &gatedRead{ready: make(chan struct{}, 2), release: make(chan struct{})}
	peer, member, tunnel := core.NewQuotaCounter(0), core.NewQuotaCounter(8), core.NewQuotaCounter(100)
	st := &shapedStream{quota: tunnel, Stream: &shapedStream{quota: member, Stream: &shapedStream{quota: peer, Stream: raw}}}
	type result struct {
		n   int
		err error
	}
	done := make(chan result, 2)
	for range 2 {
		go func() { n, err := st.Read(make([]byte, 16)); done <- result{n, err} }()
	}
	for range 2 {
		select {
		case <-raw.ready:
		case <-time.After(time.Second):
			close(raw.release)
			t.Fatal("idle reader held the quota")
		}
	}
	close(raw.release)
	a, b := <-done, <-done
	if a.n == 0 {
		a, b = b, a
	}
	if a.n != 8 || !errors.Is(a.err, io.EOF) || b.n != 0 || !errors.Is(b.err, ErrPeerQuotaExceeded) {
		t.Fatalf("unexpected reads %v %v", a, b)
	}
	for _, q := range []*core.QuotaCounter{peer, member, tunnel} {
		if q.Used() != 8 {
			t.Fatalf("counter charged %d, want 8", q.Used())
		}
	}
}
