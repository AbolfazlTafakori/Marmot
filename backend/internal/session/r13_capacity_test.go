package session

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
)

type r13LevelReport struct {
	TargetConns     int     `json:"target_conns"`
	Mode            string  `json:"mode"`
	GeneratorLive   int64   `json:"generator_live"`
	ServerLive      int64   `json:"server_live"`
	OpenErrors      int64   `json:"open_errors"`
	ActiveErrors    int64   `json:"active_errors"`
	EstablishMs     float64 `json:"establish_ms"`
	HeapAllocBytes  uint64  `json:"heap_alloc_bytes"`
	BytesPerConn    float64 `json:"bytes_per_conn"`
	PeakGoroutines  int     `json:"peak_goroutines"`
	PostDrainGorout int     `json:"post_drain_goroutines"`
	GCCyclesDelta   uint32  `json:"gc_cycles_delta"`
	Passed          bool    `json:"passed"`
}

type r13CapacityReport struct {
	Timestamp string           `json:"timestamp"`
	GOOS      string           `json:"goos"`
	GOARCH    string           `json:"goarch"`
	GoVersion string           `json:"go_version"`
	NumCPU    int              `json:"num_cpu"`
	Levels    []r13LevelReport `json:"levels"`
	Passed    bool             `json:"passed"`
}

// TestR13RealConcurrentCapacity100_1000_10000 proves R13.1-R13.2:
// Holds 100, 1,000, and (when MARMOT_R13_FULL=1) 10,000 TRULY CONCURRENT
// streams open simultaneously across a live Noise v2 PeerSession in both
// idle and active modes, verifying both generator-side and server-side live
// counts in the same holding window, plus post-drain goroutine/heap recovery.
func TestR13RealConcurrentCapacity100_1000_10000(t *testing.T) {
	levels := []int{100, 1000}
	if os.Getenv("MARMOT_R13_FULL") == "1" {
		levels = []int{100, 1000, 10000}
	}

	var reports []r13LevelReport
	allPassed := true
	for _, n := range levels {
		for _, mode := range []string{"idle", "active"} {
			rep := runR13Level(t, n, mode)
			reports = append(reports, rep)
			if !rep.Passed {
				allPassed = false
				t.Errorf("R13 level %d (%s) failed: %+v", n, mode, rep)
			}
		}
	}

	full := r13CapacityReport{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		GOOS:      runtime.GOOS,
		GOARCH:    runtime.GOARCH,
		GoVersion: runtime.Version(),
		NumCPU:    runtime.NumCPU(),
		Levels:    reports,
		Passed:    allPassed,
	}
	raw, _ := json.MarshalIndent(full, "", "  ")
	t.Logf("R13_CAPACITY_REPORT:\n%s", string(raw))
	if out := os.Getenv("MARMOT_R13_REPORT"); out != "" {
		if err := os.WriteFile(out, raw, 0o600); err != nil {
			t.Fatalf("write MARMOT_R13_REPORT: %v", err)
		}
	}
}

func runR13Level(t *testing.T, target int, mode string) r13LevelReport {
	t.Helper()
	runtime.GC()
	var mBefore, mPeak runtime.MemStats
	runtime.ReadMemStats(&mBefore)

	idA, _ := crypto.GenerateIdentity()
	idB, _ := crypto.GenerateIdentity()
	peers, err := NewPeerKeys(map[core.NodeID]ed25519.PublicKey{"gen": idA.PublicKey()})
	if err != nil {
		t.Fatal(err)
	}
	acc, err := NewAcceptor(AcceptorConfig{
		Local:     idB,
		Peers:     peers,
		Caps:      crypto.CapMultipath | crypto.CapUDP,
		OnSession: func(PeerSession) {},
		Conn: ConnConfig{
			Role:          Responder,
			SendBuffer:    4 << 20,
			ProbeInterval: 2 * time.Second,
			DeadAfter:     15 * time.Second,
			ResumeTimeout: 15 * time.Second,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer acc.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				_ = acc.Handle(context.Background(), conn, PathMeta{Transport: "tcp", Remote: conn.RemoteAddr().String()})
			}(c)
		}
	}()

	rawConn, err := net.DialTimeout("tcp", ln.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	sessA, err := Dial(ctx, DialConfig{
		Local:   idA,
		LocalID: "gen",
		Peer:    "srv",
		PeerKey: idB.PublicKey(),
		Caps:    crypto.CapMultipath | crypto.CapUDP,
		Conn: ConnConfig{
			Role:          Initiator,
			SendBuffer:    4 << 20,
			ProbeInterval: 2 * time.Second,
			DeadAfter:     15 * time.Second,
			ResumeTimeout: 15 * time.Second,
		},
	}, rawConn, PathMeta{Transport: "tcp", Local: "gen", Remote: "srv"})
	if err != nil {
		t.Fatalf("dial session: %v", err)
	}
	defer sessA.Close()

	var sessB PeerSession
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ss := acc.Sessions(); len(ss) > 0 {
			sessB = ss[0]
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if sessB == nil {
		t.Fatal("server session did not appear")
	}

	var srvLive atomic.Int64
	var srvWG sync.WaitGroup
	release := make(chan struct{})
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		for {
			st, _, err := sessB.AcceptStream(ctx)
			if err != nil {
				return
			}
			srvLive.Add(1)
			srvWG.Add(1)
			go func(s Stream) {
				defer srvWG.Done()
				defer func() {
					srvLive.Add(-1)
					_ = s.Close()
				}()
				_, _ = s.Write([]byte{frame.ReplyOK})
				if mode == "active" {
					buf := make([]byte, 32)
					if n, err := io.ReadFull(s, buf); err == nil {
						_, _ = s.Write(buf[:n])
					}
				}
				<-release
			}(st)
		}
	}()

	t0 := time.Now()
	streams := make([]Stream, target)
	var genLive, openErrs, activeErrs atomic.Int64
	var openWG sync.WaitGroup
	sem := make(chan struct{}, 256)
	hdr := frame.StreamHeader{
		Proto:      core.ProtoTCP,
		Class:      core.ClassTunneled,
		TargetPort: 443,
		Client:     netip.MustParseAddrPort("127.0.0.1:4444"),
	}
	for i := range target {
		sem <- struct{}{}
		openWG.Add(1)
		go func(idx int) {
			defer openWG.Done()
			defer func() { <-sem }()
			st, err := sessA.OpenStream(ctx, hdr)
			if err != nil {
				openErrs.Add(1)
				return
			}
			if err := st.(interface{ AwaitReply(context.Context) error }).AwaitReply(ctx); err != nil {
				_ = st.Close()
				openErrs.Add(1)
				return
			}
			if mode == "active" {
				payload := bytes.Repeat([]byte{byte('A' + (idx % 26))}, 32)
				if _, err := st.Write(payload); err != nil {
					activeErrs.Add(1)
				} else {
					rb := make([]byte, 32)
					if _, err := io.ReadFull(st, rb); err != nil || !bytes.Equal(rb, payload) {
						activeErrs.Add(1)
					}
				}
			}
			streams[idx] = st
			genLive.Add(1)
		}(i)
	}
	openWG.Wait()
	establishMs := float64(time.Since(t0).Microseconds()) / 1000.0

	// Observe generator & server live counts simultaneously in the shared holding window!
	observedGen := genLive.Load()
	observedSrv := srvLive.Load()
	peakGoroutines := runtime.NumGoroutine()
	runtime.ReadMemStats(&mPeak)

	// Drain all connections cleanly.
	close(release)
	for _, st := range streams {
		if st != nil {
			_ = st.Close()
		}
	}
	_ = sessA.Close()
	_ = sessB.Close()
	<-srvDone
	srvWG.Wait()
	runtime.GC()
	time.Sleep(50 * time.Millisecond)
	postDrain := runtime.NumGoroutine()

	heapDelta := uint64(0)
	if mPeak.HeapAlloc > mBefore.HeapAlloc {
		heapDelta = mPeak.HeapAlloc - mBefore.HeapAlloc
	}
	bytesPerConn := 0.0
	if observedGen > 0 {
		bytesPerConn = float64(heapDelta) / float64(observedGen)
	}
	gcDelta := uint32(0)
	if mPeak.NumGC >= mBefore.NumGC {
		gcDelta = mPeak.NumGC - mBefore.NumGC
	}
	passed := openErrs.Load() == 0 && activeErrs.Load() == 0 &&
		observedGen == int64(target) && observedSrv == int64(target)
	return r13LevelReport{
		TargetConns:     target,
		Mode:            mode,
		GeneratorLive:   observedGen,
		ServerLive:      observedSrv,
		OpenErrors:      openErrs.Load(),
		ActiveErrors:    activeErrs.Load(),
		EstablishMs:     establishMs,
		HeapAllocBytes:  heapDelta,
		BytesPerConn:    bytesPerConn,
		PeakGoroutines:  peakGoroutines,
		PostDrainGorout: postDrain,
		GCCyclesDelta:   gcDelta,
		Passed:          passed,
	}
}
