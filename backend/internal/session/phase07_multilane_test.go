package session

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"io"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"marmot/internal/core"
	"marmot/internal/frame"
)

func TestPhase07NewlyCoveredLenNoDoubleCount(t *testing.T) {
	var rs rangeSet
	if got := newlyCoveredLen(rs.spans(), 0, 1000); got != 1000 {
		t.Fatalf("initial newlyCoveredLen = %d, want 1000", got)
	}
	rs.add(0, 1000)
	if got := newlyCoveredLen(rs.spans(), 0, 1000); got != 0 {
		t.Fatalf("duplicate newlyCoveredLen = %d, want 0", got)
	}
	if got := newlyCoveredLen(rs.spans(), 500, 1500); got != 500 {
		t.Fatalf("overlap newlyCoveredLen = %d, want 500", got)
	}
}

type stallConn struct {
	net.Conn
	mu     sync.Mutex
	paused bool
	resume chan struct{}
}

func newStallConn(c net.Conn) *stallConn {
	return &stallConn{Conn: c, resume: make(chan struct{})}
}

func (s *stallConn) PauseReads() {
	s.mu.Lock()
	if !s.paused {
		s.paused = true
		s.resume = make(chan struct{})
	}
	s.mu.Unlock()
}

func (s *stallConn) ResumeReads() {
	s.mu.Lock()
	if s.paused {
		s.paused = false
		close(s.resume)
	}
	s.mu.Unlock()
}

func (s *stallConn) waitUntilResumed() {
	s.mu.Lock()
	paused, ch := s.paused, s.resume
	s.mu.Unlock()
	if paused {
		<-ch
	}
}

func (s *stallConn) Read(b []byte) (int, error) {
	s.waitUntilResumed()
	n, err := s.Conn.Read(b)
	// Pause can race a read that is already inside the kernel. Hold that
	// result too, even if it includes an entire batch of ACKs.
	s.waitUntilResumed()
	return n, err
}

func newPhase07V2(t *testing.T, lanes, targetActiveLanes int) (*MPSession, *MPSession, []*stallConn) {
	t.Helper()
	ts := startServer(t, map[core.NodeID]ed25519.PublicKey{"a": idA.PublicKey()}, 2)
	cfg := testConnConfig(Initiator)
	cfg.TargetActiveLanes = targetActiveLanes
	cfg.SendBuffer = 2 << 20

	sc0 := newStallConn(ts.dialRaw(t).(net.Conn))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := Dial(ctx, DialConfig{
		Local:   idA,
		LocalID: "a",
		Peer:    "b",
		PeerKey: idB.PublicKey(),
		Caps:    ts.caps,
		Conn:    cfg,
	}, sc0, metaN(0))
	if err != nil {
		t.Fatalf("dial v2: %v", err)
	}
	b := ts.next(t)
	t.Cleanup(func() {
		sc0.ResumeReads()
		_ = a.Close()
		_ = b.Close()
	})
	conns := []*stallConn{sc0}
	for i := 1; i < lanes; i++ {
		sc := newStallConn(ts.dialRaw(t).(net.Conn))
		conns = append(conns, sc)
		t.Cleanup(sc.ResumeReads)
		if err := a.Join(ctx, sc, metaN(i), false); err != nil {
			t.Fatalf("join lane %d: %v", i, err)
		}
	}
	waitFor(t, func() bool { return len(b.Stats().Paths) == lanes })
	return a.(*MPSession), b.(*MPSession), conns
}

func TestPhase07HonestAckedOffStopsWhenAcksStall(t *testing.T) {
	sessA, sessB, conns := newPhase07V2(t, 1, 1)
	sc0 := conns[0]

	go func() {
		st, _, err := sessB.AcceptStream(context.Background())
		if err != nil {
			return
		}
		defer st.Close()
		_, _ = st.Write([]byte{frame.ReplyOK})
		_, _ = io.Copy(io.Discard, st)
	}()

	stA, err := sessA.OpenStream(context.Background(), frame.StreamHeader{Proto: core.ProtoTCP, Class: core.ClassTunneled, TargetPort: 80, Client: netip.MustParseAddrPort("127.0.0.1:1001")})
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	defer stA.Close()
	if err := stA.(interface{ AwaitReply(context.Context) error }).AwaitReply(context.Background()); err != nil {
		t.Fatalf("await reply: %v", err)
	}

	if _, err := stA.Write(bytes.Repeat([]byte("A"), 64<<10)); err != nil {
		t.Fatalf("initial write: %v", err)
	}
	waitFor(t, func() bool { stats := sessA.Stats(); return stats.SentOff >= 64<<10 && stats.AckedOff == stats.SentOff })
	before := sessA.Stats()

	// Pause incoming ACKs on lane 0, then write 128 KiB locally.
	sc0.PauseReads()
	frozen := sessA.Stats().AckedOff
	if _, err := stA.Write(bytes.Repeat([]byte("B"), 128<<10)); err != nil {
		t.Fatalf("write while acks stalled: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	during := sessA.Stats()
	if during.SentOff <= before.SentOff {
		t.Fatalf("SentOff should grow on local write: before=%d during=%d", before.SentOff, during.SentOff)
	}
	if during.AckedOff != frozen {
		t.Fatalf("ACKs advanced while paused: %d -> %d", frozen, during.AckedOff)
	}
	if during.AckedOff >= during.SentOff {
		t.Fatalf("AckedOff must NOT grow to SentOff while ACKs are stalled: sent=%d acked=%d", during.SentOff, during.AckedOff)
	}

	sc0.ResumeReads()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := sessA.Stats()
		if st.AckedOff == st.SentOff {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st := sessA.Stats(); st.AckedOff != st.SentOff {
		t.Fatalf("AckedOff=%d != SentOff=%d paths=%+v", st.AckedOff, st.SentOff, st.Paths)
	}
}

func TestPhase07ActiveActiveTwoLanesRealUsefulPayload(t *testing.T) {
	sessA, sessB, _ := newPhase07V2(t, 2, 2)

	const totalBytes = 2 << 20
	payload := make([]byte, totalBytes)
	for i := range payload {
		payload[i] = byte((i * 31) ^ (i >> 8))
	}
	wantSum := sha256.Sum256(payload)

	recvSumCh := make(chan [32]byte, 1)
	go func() {
		st, _, err := sessB.AcceptStream(context.Background())
		if err != nil {
			return
		}
		defer st.Close()
		_, _ = st.Write([]byte{frame.ReplyOK})
		h := sha256.New()
		_, _ = io.Copy(h, st)
		var sum [32]byte
		copy(sum[:], h.Sum(nil))
		recvSumCh <- sum
	}()

	stA, err := sessA.OpenStream(context.Background(), frame.StreamHeader{Proto: core.ProtoTCP, Class: core.ClassTunneled, TargetPort: 443, Client: netip.MustParseAddrPort("127.0.0.1:1002")})
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	if err := stA.(interface{ AwaitReply(context.Context) error }).AwaitReply(context.Background()); err != nil {
		t.Fatalf("await reply: %v", err)
	}
	for off := 0; off < len(payload); off += 16 << 10 {
		if _, err := stA.Write(payload[off : off+(16<<10)]); err != nil {
			t.Fatalf("write at %d: %v", off, err)
		}
	}
	if cw, ok := stA.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}

	select {
	case gotSum := <-recvSumCh:
		if gotSum != wantSum {
			t.Fatal("SHA-256 mismatch across active-active 2-lane transfer")
		}
	case <-time.After(8 * time.Second):
		t.Fatal("timeout waiting for receiver")
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := sessA.Stats()
		if st.AckedOff == st.SentOff {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st := sessA.Stats(); st.AckedOff != st.SentOff {
		t.Fatalf("AckedOff=%d != SentOff=%d paths=%+v", st.AckedOff, st.SentOff, st.Paths)
	}

	st := sessA.Stats()
	if len(st.Paths) != 2 {
		t.Fatalf("expected 2 paths, got %d", len(st.Paths))
	}
	var sumUsefulAcked uint64
	for i, p := range st.Paths {
		if !p.Active {
			t.Fatalf("lane %d (%s) expected Active=true in active-active mode", i, p.Meta.Remote)
		}
		if p.UsefulBytesSent == 0 || p.UsefulBytesAcked == 0 {
			t.Fatalf("lane %d (%s) carried zero useful payload: sent=%d acked=%d", i, p.Meta.Remote, p.UsefulBytesSent, p.UsefulBytesAcked)
		}
		sumUsefulAcked += p.UsefulBytesAcked
	}
	if sumUsefulAcked != st.AckedOff {
		t.Fatalf("sum(UsefulBytesAcked)=%d != AckedOff=%d", sumUsefulAcked, st.AckedOff)
	}
}

func TestPhase07WarmStandbyFailoverDuringFINAndHalfClose(t *testing.T) {
	sessA, sessB, conns := newPhase07V2(t, 2, 1)

	const reqSize = 256 << 10
	req := bytes.Repeat([]byte("Q"), reqSize)
	respData := bytes.Repeat([]byte("R"), 64<<10)

	go func() {
		st, _, err := sessB.AcceptStream(context.Background())
		if err != nil {
			return
		}
		defer st.Close()
		_, _ = st.Write([]byte{frame.ReplyOK})
		got, err := io.ReadAll(st)
		if err != nil || len(got) != reqSize {
			return
		}
		_, _ = st.Write(respData)
		if cw, ok := st.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}()

	stA, err := sessA.OpenStream(context.Background(), frame.StreamHeader{Proto: core.ProtoTCP, Class: core.ClassTunneled, TargetPort: 8080, Client: netip.MustParseAddrPort("127.0.0.1:1003")})
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	defer stA.Close()
	if err := stA.(interface{ AwaitReply(context.Context) error }).AwaitReply(context.Background()); err != nil {
		t.Fatalf("await reply: %v", err)
	}

	if _, err := stA.Write(req[:reqSize/2]); err != nil {
		t.Fatalf("write first half: %v", err)
	}
	// Hard-kill primary lane 0 mid-transfer right before second half + FIN.
	_ = conns[0].Close()
	if _, err := stA.Write(req[reqSize/2:]); err != nil {
		t.Fatalf("write second half: %v", err)
	}
	if cw, ok := stA.(interface{ CloseWrite() error }); ok {
		if err := cw.CloseWrite(); err != nil {
			t.Fatalf("CloseWrite: %v", err)
		}
	}

	gotResp, err := io.ReadAll(stA)
	if err != nil {
		t.Fatalf("read response after lane0 kill during FIN: %v", err)
	}
	if !bytes.Equal(gotResp, respData) {
		t.Fatalf("response mismatch: got %d bytes, want %d", len(gotResp), len(respData))
	}
}

func TestPhase07VIPAndBulkFairnessBothMakeProgress(t *testing.T) {
	sessA, sessB, _ := newPhase07V2(t, 2, 2)

	const streamBytes = 512 << 10
	var wg sync.WaitGroup
	wg.Add(2)
	for range 2 {
		go func() {
			defer wg.Done()
			st, _, err := sessB.AcceptStream(context.Background())
			if err != nil {
				return
			}
			defer st.Close()
			_, _ = st.Write([]byte{frame.ReplyOK})
			n, _ := io.Copy(io.Discard, st)
			if n != streamBytes {
				t.Errorf("receiver got %d bytes, want %d", n, streamBytes)
			}
		}()
	}

	vipSt, err := sessA.OpenStream(context.Background(), frame.StreamHeader{Proto: core.ProtoTCP, Class: core.ClassVIP, TargetPort: 443, Client: netip.MustParseAddrPort("127.0.0.1:1004")})
	if err != nil {
		t.Fatalf("open vip: %v", err)
	}
	bulkSt, err := sessA.OpenStream(context.Background(), frame.StreamHeader{Proto: core.ProtoTCP, Class: core.ClassTunneled, TargetPort: 443, Client: netip.MustParseAddrPort("127.0.0.1:1005")})
	if err != nil {
		t.Fatalf("open bulk: %v", err)
	}
	if err := vipSt.(interface{ AwaitReply(context.Context) error }).AwaitReply(context.Background()); err != nil {
		t.Fatalf("vip reply: %v", err)
	}
	if err := bulkSt.(interface{ AwaitReply(context.Context) error }).AwaitReply(context.Background()); err != nil {
		t.Fatalf("bulk reply: %v", err)
	}

	var sendWG sync.WaitGroup
	sendWG.Add(2)
	sendAll := func(st Stream, fill byte) {
		defer sendWG.Done()
		buf := bytes.Repeat([]byte{fill}, 16<<10)
		for rem := streamBytes; rem > 0; rem -= len(buf) {
			if _, err := st.Write(buf); err != nil {
				t.Errorf("write failed: %v", err)
				return
			}
		}
		if cw, ok := st.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}
	go sendAll(vipSt, 'V')
	go sendAll(bulkSt, 'B')
	sendWG.Wait()
	wg.Wait()
}
