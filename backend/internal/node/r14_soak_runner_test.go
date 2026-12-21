package node

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/testcert"
)

// parseSoakDuration strictly validates MARMOT_SOAK_DURATION and release-mode
// requirements (R14.1):
//   - Invalid duration syntax or <= 0 ALWAYS returns an error (never falls back to 2s).
//   - In release mode (releaseMode == true), missing duration or duration < 72h
//     ALWAYS returns an error.
func parseSoakDuration(raw string, releaseMode bool) (time.Duration, error) {
	if raw == "" {
		if releaseMode {
			return 0, errors.New("MARMOT_SOAK_DURATION is required in release mode (must be >= 72h)")
		}
		return 3 * time.Second, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid MARMOT_SOAK_DURATION %q: %w", raw, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("MARMOT_SOAK_DURATION must be > 0, got %v", d)
	}
	if releaseMode && d < 72*time.Hour {
		return 0, fmt.Errorf("release soak requires >= 72h, got %v", d)
	}
	return d, nil
}

type soakHeartbeat struct {
	Timestamp   string  `json:"timestamp"`
	ElapsedSec  float64 `json:"elapsed_s"`
	Samples     int64   `json:"samples"`
	Errors      int64   `json:"errors"`
	Reloads     int64   `json:"reloads"`
	HeapAlloc   uint64  `json:"heap_alloc_bytes"`
	Goroutines  int     `json:"goroutines"`
	GCCycles    uint32  `json:"gc_cycles"`
	SHA256Valid bool    `json:"sha256_valid"`
}

// TestR14SoakDurationValidationNegativeControls proves R14.1: invalid durations
// and short release-mode durations are strictly rejected.
func TestR14SoakDurationValidationNegativeControls(t *testing.T) {
	if _, err := parseSoakDuration("not-a-duration", false); err == nil {
		t.Fatal("expected error for invalid duration syntax")
	}
	if _, err := parseSoakDuration("-5s", false); err == nil {
		t.Fatal("expected error for negative duration")
	}
	if _, err := parseSoakDuration("", true); err == nil {
		t.Fatal("expected error for missing duration in release mode")
	}
	if _, err := parseSoakDuration("2s", true); err == nil {
		t.Fatal("expected error for 2s duration in release mode")
	}
	d, err := parseSoakDuration("72h", true)
	if err != nil || d != 72*time.Hour {
		t.Fatalf("expected 72h in release mode, got (%v, %v)", d, err)
	}
}

// TestR14MultiTunnelSoakRunner runs the hardened R14 soak workload:
//   - Two independent tunnels (tun-a, tun-b) on a shared peer pair with 2 endpoints
//   - Continuous long-lived TCP stream on tun-b with SHA-256 verification
//   - Periodic short-connection churn and selective hot reloads on tun-a
//   - Periodic JSONL heartbeat logging (bounded size) to MARMOT_SOAK_LOG
func TestR14MultiTunnelSoakRunner(t *testing.T) {
	releaseMode := os.Getenv("MARMOT_SOAK_RELEASE") == "1"
	dur, err := parseSoakDuration(os.Getenv("MARMOT_SOAK_DURATION"), releaseMode)
	if err != nil {
		t.Fatal(err)
	}
	hbInterval := 1 * time.Second
	if dur >= 1*time.Hour {
		hbInterval = 60 * time.Second
	}

	backendA := startTaggedTCPEcho(t, "A:")
	backendB := startTaggedTCPEcho(t, "B:")
	entry, makeEntry, userA, userB := startDualLab(t, backendA, backendB)
	connB, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", userB), 3*time.Second)
	if err != nil {
		t.Fatalf("dial long-lived tun-b: %v", err)
	}
	defer connB.Close()

	var logFile *os.File
	if logPath := os.Getenv("MARMOT_SOAK_LOG"); logPath != "" {
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			t.Fatalf("open MARMOT_SOAK_LOG: %v", err)
		}
		defer f.Close()
		logFile = f
	}

	wantHash := sha256.New()
	gotHash := sha256.New()
	start := time.Now()
	end := start.Add(dur)
	nextHB := start.Add(hbInterval)
	var samples, errs, reloads int64

	for time.Now().Before(end) {
		// 1) Long-lived tun-b stream chunk.
		chunk := []byte(fmt.Sprintf("soak-b-%08d|", samples))
		wantHash.Write(chunk)
		_ = connB.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := connB.Write(chunk); err != nil {
			t.Fatalf("tun-b write failed (reset): %v", err)
		}
		rb := make([]byte, len(chunk)+2) // "B:" prefix on first read? No, tagged echo prefixes each read!
		_ = rb
		// Tagged echo server echoes "B:" + read chunk per write!
		wantResp := append([]byte("B:"), chunk...)
		got := make([]byte, len(wantResp))
		if _, err := io.ReadFull(connB, got); err != nil {
			t.Fatalf("tun-b read failed (reset): %v", err)
		}
		if !bytes.Equal(got, wantResp) {
			t.Fatalf("tun-b data corruption: got %q want %q", got, wantResp)
		}
		gotHash.Write(got[2:])

		// 2) Short-connection churn on tun-a.
		if resp, err := dialTCPExpect(fmt.Sprintf("127.0.0.1:%d", userA), "churn"); err != nil || resp != "A:churn" {
			errs++
		}
		samples++

		// 3) Periodic selective reload on tun-a every 25 samples.
		if samples%25 == 0 {
			reloads++
			if err := entry.Reload(parse(t, makeEntry(int(reloads)))); err != nil {
				t.Fatalf("selective reload %d failed: %v", reloads, err)
			}
		}

		// 4) Periodic structured heartbeat.
		if now := time.Now(); now.After(nextHB) {
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			hb := soakHeartbeat{
				Timestamp:   now.UTC().Format(time.RFC3339),
				ElapsedSec:  now.Sub(start).Seconds(),
				Samples:     samples,
				Errors:      errs,
				Reloads:     reloads,
				HeapAlloc:   ms.HeapAlloc,
				Goroutines:  runtime.NumGoroutine(),
				GCCycles:    ms.NumGC,
				SHA256Valid: bytes.Equal(wantHash.Sum(nil), gotHash.Sum(nil)),
			}
			line, _ := json.Marshal(hb)
			t.Logf("SOAK_HEARTBEAT %s", string(line))
			if logFile != nil {
				_, _ = logFile.Write(append(line, '\n'))
			}
			nextHB = now.Add(hbInterval)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if !bytes.Equal(wantHash.Sum(nil), gotHash.Sum(nil)) {
		t.Fatal("final SHA-256 mismatch on long-lived tun-b stream")
	}
	if errs > 0 {
		t.Fatalf("observed %d churn errors during soak", errs)
	}
}

func startDualLab(t *testing.T, backendA, backendB uint16) (entry *Node, makeEntry func(int) string, userA, userB uint16) {
	t.Helper()
	return startDualLabCarrier(t, backendA, backendB, "tcp")
}

func startDualLabCarrier(t *testing.T, backendA, backendB uint16, carrier string) (entry *Node, makeEntry func(int) string, userA, userB uint16) {
	return startTrafficLab(t, backendA, backendB, carrier, 2, 2, false)
}

func startTrafficLab(t *testing.T, backendA, backendB uint16, carrier string, tunnels, lanes int, udp bool) (entry *Node, makeEntry func(int) string, userA, userB uint16) {
	t.Helper()
	entryID, _ := crypto.GenerateIdentity()
	exitID, _ := crypto.GenerateIdentity()
	reserveExit, releaseExit := labPorts(t)
	reserveEntry, releaseEntry := labPorts(t)
	p1, p2, exitA, exitB := reserveExit(), reserveExit(), reserveExit(), reserveExit()
	userA, userB = reserveEntry(), reserveEntry()

	exitTOML := fmt.Sprintf(`
schema_version = 2
[node]
id = "exit-r14"
role = "hybrid"
identity_key_file = "unused"
[panel_integration]
preserve_client_ip = "none"
[session]
version = 2
[[transport_listen]]
transport = "tcp"
port = %d
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "entry-r14"
public_key = %q
[[tunnels]]
id = "tun-a"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-r14"
  role = "entry"
  [[tunnels.services]]
  id = "svc-a"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-b"
mode = "relay"
  [[tunnels.members]]
  peer_id = "entry-r14"
  role = "entry"
  [[tunnels.services]]
  id = "svc-b"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, p1, p2, config.FormatPublicKey(entryID.PublicKey()),
		exitA, backendA, exitB, backendB)

	makeEntry = func(rev int) string {
		return fmt.Sprintf(`
schema_version = 2
[node]
id = "entry-r14"
role = "hybrid"
identity_key_file = "unused"
[session]
version = 2
standby_paths = 2
[[peers]]
id = "exit-r14"
public_key = %q
ipv4_pool = ["127.0.0.1"]
  [[peers.endpoints]]
  transport = "tcp"
  ports = [%d, %d]
[[tunnels]]
id = "tun-a"
name = "Soak A rev %d"
mode = "relay"
  [tunnels.policy]
  target_active_lanes = 2
  max_total_lanes = 2
  [[tunnels.members]]
  peer_id = "exit-r14"
  role = "exit"
  [[tunnels.services]]
  id = "svc-a"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[[tunnels]]
id = "tun-b"
name = "Soak B Stable"
mode = "relay"
  [tunnels.policy]
  target_active_lanes = 2
  max_total_lanes = 2
  [[tunnels.members]]
  peer_id = "exit-r14"
  role = "exit"
  [[tunnels.services]]
  id = "svc-b"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
`, config.FormatPublicKey(exitID.PublicKey()), p1, p2, rev,
			userA, backendA, userB, backendB)
	}

	names := []string{"tun-a", "tun-b"}
	if tunnels == 1 {
		names = names[:1]
	}
	configure := func(cfg string) string {
		if tunnels == 1 {
			cfg, _, _ = strings.Cut(cfg, `[[tunnels]]
id = "tun-b"`)
		}
		if lanes == 1 {
			cfg = strings.NewReplacer("target_active_lanes = 2", "target_active_lanes = 1", "max_total_lanes = 2", "max_total_lanes = 1", "standby_paths = 2", "standby_paths = 1").Replace(cfg)
		}
		if udp {
			cfg = strings.ReplaceAll(cfg, `protocols = ["tcp"]`, `protocols = ["tcp","udp"]`)
		}
		return cfg
	}
	exitTOML = configure(exitTOML)
	original := makeEntry
	makeEntry = func(rev int) string { return configure(original(rev)) }
	switch carrier {
	case "tcp":
	case "http2":
		opts, cert := testcert.Loopback(t)
		const tcpCarrier = `transport = "tcp"`
		exitTOML = strings.ReplaceAll(exitTOML, tcpCarrier, fmt.Sprintf("transport = %q\noptions = {cert_file=%q,key_file=%q}", carrier, filepath.ToSlash(opts["cert_file"].(string)), filepath.ToSlash(opts["key_file"].(string))))
		base := makeEntry
		makeEntry = func(rev int) string {
			return strings.ReplaceAll(base(rev), tcpCarrier, fmt.Sprintf("transport = %q\noptions = {ca_pem=%q}", carrier, string(cert)))
		}
	default:
		t.Fatalf("unsupported lab carrier %q", carrier)
	}
	releaseExit()
	_ = startTestNode(t, exitTOML, exitID)
	releaseEntry()
	entry = startTestNode(t, makeEntry(0), entryID)
	waitTunnelsReady(t, entry, names, 10*time.Second)

	return
}
