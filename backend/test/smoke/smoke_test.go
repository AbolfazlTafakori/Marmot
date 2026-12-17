package smoke_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func freeTCPPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}

func freeUDPPort(t *testing.T) int {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := pc.LocalAddr().(*net.UDPAddr).Port
	_ = pc.Close()
	return port
}

func startTCPEcho(t *testing.T) (int, func(), *atomic.Int64) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var accepts atomic.Int64
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			accepts.Add(1)
			wg.Add(1)
			go func(conn net.Conn) {
				defer wg.Done()
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	stop := func() {
		_ = l.Close()
		wg.Wait()
	}
	t.Cleanup(stop)
	return l.Addr().(*net.TCPAddr).Port, stop, &accepts
}

func startUDPEcho(t *testing.T) (int, func()) {
	t.Helper()
	pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, from, err := pc.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = pc.WriteToUDP(buf[:n], from)
		}
	}()
	stop := func() { _ = pc.Close() }
	t.Cleanup(stop)
	return pc.LocalAddr().(*net.UDPAddr).Port, stop
}

func waitHTTPReady(t *testing.T, url string, timeout time.Duration) []byte {
	t.Helper()
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 1 * time.Second}
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return body
			}
			lastErr = fmt.Errorf("status %d: %s", resp.StatusCode, string(body))
		} else {
			lastErr = err
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatalf("HTTP %s not ready within %v: %v", url, timeout, lastErr)
	return nil
}

func buildBinary(t *testing.T, outDir string) string {
	t.Helper()
	name := "marmot"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(outDir, name)
	backendDir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/marmot")
	cmd.Dir = backendDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build marmot failed: %v\n%s", err, string(out))
	}
	return bin
}

func keygen(t *testing.T, bin, outPath string) string {
	t.Helper()
	cmd := exec.Command(bin, "keygen", "-out", outPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("keygen %s failed: %v\n%s", outPath, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func startMarmot(t *testing.T, bin, cfgPath, logPath string) (*exec.Cmd, func()) {
	t.Helper()
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "run", "-config", cfgPath)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		t.Fatalf("start marmot (%s): %v", cfgPath, err)
	}
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		if runtime.GOOS == "windows" {
			_ = cmd.Process.Kill()
		} else {
			_ = cmd.Process.Signal(os.Interrupt)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
		_ = logFile.Close()
	}
	t.Cleanup(stop)
	return cmd, stop
}

func verifyTCPEcho(addr string, payload []byte) error {
	c, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		return fmt.Errorf("dial %s: %w", addr, err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write(payload); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(c, got); err != nil {
		return fmt.Errorf("read: %w", err)
	}
	if !bytes.Equal(got, payload) {
		return fmt.Errorf("payload mismatch: sha256 got=%s want=%s", sha256Hex(got), sha256Hex(payload))
	}
	return nil
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// TestPhase00TwoNodeLegacySmoke validates the isolated two-node baseline:
// binary + embedded panel startup, legacy config pairing, TCP & UDP payload
// verification, status endpoint, valid reload, invalid reload rejection with
// service preservation, negative control (dead destination detection), and
// clean stop.
func TestPhase00TwoNodeLegacySmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 2-node binary smoke test in -short mode")
	}
	dir := t.TempDir()
	bin := buildBinary(t, dir)

	iranKey := filepath.Join(dir, "iran.key")
	kharejKey := filepath.Join(dir, "kharej.key")
	ik := keygen(t, bin, iranKey)
	kk := keygen(t, bin, kharejKey)

	tcpEchoPort, stopTCPEcho, tcpAccepts := startTCPEcho(t)
	udpEchoPort, _ := startUDPEcho(t)

	tlsPort := freeTCPPort(t)
	kharejAPI := freeTCPPort(t)
	iranAPI := freeTCPPort(t)
	iranTCPIn := freeTCPPort(t)
	iranTCPInReload := freeTCPPort(t)
	iranUDPIn := freeUDPPort(t)

	kharejCfgPath := filepath.Join(dir, "kharej.toml")
	iranCfgPath := filepath.Join(dir, "iran.toml")

	kharejCfg := fmt.Sprintf(`[node]
id = "smoke-kharej"
identity_key_file = %q

[[transport_listen]]
transport = "tls"
port = %d

[[peers]]
id = "smoke-iran"
public_key = %q

[api]
listen = "127.0.0.1:%d"
data_dir = %q
`, filepath.ToSlash(kharejKey), tlsPort, ik, kharejAPI, filepath.ToSlash(filepath.Join(dir, "data-k")))

	iranCfg := fmt.Sprintf(`[node]
id = "smoke-iran"
identity_key_file = %q

[steering]
tunneled_ports = [%d, %d]
protocols = ["tcp", "udp"]

[steering.port_map]
%d = %d
%d = %d

[steering.port_protocols]
%d = ["tcp"]
%d = ["udp"]

[session]
probe_interval = "250ms"
standby_paths = 0

[[peers]]
id = "smoke-kharej"
public_key = %q
ipv4_pool = ["127.0.0.1"]

  [[peers.endpoints]]
  transport = "tls"
  ports = [%d]
  options = { sni = "www.example.com" }

[api]
listen = "127.0.0.1:%d"
data_dir = %q
`, filepath.ToSlash(iranKey),
		iranTCPIn, iranUDPIn,
		iranTCPIn, tcpEchoPort,
		iranUDPIn, udpEchoPort,
		iranTCPIn, iranUDPIn,
		kk, tlsPort,
		iranAPI, filepath.ToSlash(filepath.Join(dir, "data-i")))

	if err := os.WriteFile(kharejCfgPath, []byte(kharejCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(iranCfgPath, []byte(iranCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	_, stopK := startMarmot(t, bin, kharejCfgPath, filepath.Join(dir, "kharej.log"))
	_, stopI := startMarmot(t, bin, iranCfgPath, filepath.Join(dir, "iran.log"))

	// 1. Verify both APIs and embedded web panel come up.
	kHealth := waitHTTPReady(t, fmt.Sprintf("http://127.0.0.1:%d/api/v1/healthz", kharejAPI), 10*time.Second)
	iHealth := waitHTTPReady(t, fmt.Sprintf("http://127.0.0.1:%d/api/v1/healthz", iranAPI), 10*time.Second)
	if !strings.Contains(string(kHealth), "ok") || !strings.Contains(string(iHealth), "ok") {
		t.Fatalf("unexpected health payloads: k=%s i=%s", kHealth, iHealth)
	}
	panelHTML := waitHTTPReady(t, fmt.Sprintf("http://127.0.0.1:%d/", iranAPI), 10*time.Second)
	if !strings.Contains(strings.ToLower(string(panelHTML)), "<html") {
		t.Fatalf("embedded web panel did not return HTML: %q", string(panelHTML[:min(len(panelHTML), 200)]))
	}

	// 2. Wait for 2-node session to establish and verify TCP data byte-for-byte.
	tcpPayload := bytes.Repeat([]byte("marmot-phase00-tcp-check-"), 2048) // 51.2 KiB
	deadline := time.Now().Add(15 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		lastErr = verifyTCPEcho(fmt.Sprintf("127.0.0.1:%d", iranTCPIn), tcpPayload)
		if lastErr == nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if lastErr != nil {
		iLog, _ := os.ReadFile(filepath.Join(dir, "iran.log"))
		kLog, _ := os.ReadFile(filepath.Join(dir, "kharej.log"))
		t.Fatalf("TCP tunnel echo failed: %v\n--- iran.log ---\n%s\n--- kharej.log ---\n%s", lastErr, iLog, kLog)
	}
	if tcpAccepts.Load() < 1 {
		t.Fatalf("expected >= 1 backend TCP accept, got %d", tcpAccepts.Load())
	}

	// 2b. Phase 01 regression: verify TCP half-close (CloseWrite) over the real 2-node binaries.
	{
		hcConn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", iranTCPIn), 3*time.Second)
		if err != nil {
			t.Fatalf("half-close dial: %v", err)
		}
		_ = hcConn.SetDeadline(time.Now().Add(5 * time.Second))
		hcPayload := bytes.Repeat([]byte("phase01-halfclose-"), 1024)
		if _, err := hcConn.Write(hcPayload); err != nil {
			_ = hcConn.Close()
			t.Fatalf("half-close write: %v", err)
		}
		if err := hcConn.(*net.TCPConn).CloseWrite(); err != nil {
			_ = hcConn.Close()
			t.Fatalf("half-close CloseWrite: %v", err)
		}
		got, err := io.ReadAll(hcConn)
		_ = hcConn.Close()
		if err != nil || !bytes.Equal(got, hcPayload) {
			t.Fatalf("half-close read mismatch: got %d/%d bytes err=%v", len(got), len(hcPayload), err)
		}
	}

	// 3. Verify UDP datagram transfer byte-for-byte.
	uc, err := net.DialTimeout("udp", fmt.Sprintf("127.0.0.1:%d", iranUDPIn), 3*time.Second)
	if err != nil {
		t.Fatalf("dial udp: %v", err)
	}
	defer uc.Close()
	_ = uc.SetDeadline(time.Now().Add(5 * time.Second))
	udpMsg := []byte("marmot-phase00-udp-datagram-payload")
	if _, err := uc.Write(udpMsg); err != nil {
		t.Fatalf("udp write: %v", err)
	}
	udpBuf := make([]byte, 1024)
	n, err := uc.Read(udpBuf)
	if err != nil {
		t.Fatalf("udp read: %v", err)
	}
	if !bytes.Equal(udpBuf[:n], udpMsg) {
		t.Fatalf("udp mismatch: got %q want %q", udpBuf[:n], udpMsg)
	}

	// 4. Create an admin, authenticate via panel API, check status, and perform
	// a live valid reload + live invalid reload rejection preserving service.
	adminCmd := exec.Command(bin, "admin", "create", "-config", iranCfgPath, "-username", "smokeadmin", "-role", "owner")
	adminCmd.Env = append(os.Environ(), "MARMOT_ADMIN_PASSWORD=smoke-test-password-1234")
	if out, err := adminCmd.CombinedOutput(); err != nil {
		t.Fatalf("marmot admin create failed: %v\n%s", err, string(out))
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	apiClient := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	apiBase := fmt.Sprintf("http://127.0.0.1:%d/api/v1", iranAPI)

	loginBody, _ := json.Marshal(map[string]string{
		"username": "smokeadmin",
		"password": "smoke-test-password-1234",
	})
	resp, err := apiClient.Post(apiBase+"/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		t.Fatalf("api login: %v", err)
	}
	var loginResp struct {
		CSRF string `json:"csrfToken"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&loginResp); err != nil {
		_ = resp.Body.Close()
		t.Fatalf("decode login response: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || loginResp.CSRF == "" {
		t.Fatalf("login failed: status=%d csrf=%q", resp.StatusCode, loginResp.CSRF)
	}

	// Check live node status via API.
	statusResp, err := apiClient.Get(apiBase + "/node/status")
	if err != nil {
		t.Fatalf("get node status: %v", err)
	}
	statusBody, _ := io.ReadAll(statusResp.Body)
	_ = statusResp.Body.Close()
	if statusResp.StatusCode != http.StatusOK || !strings.Contains(string(statusBody), "smoke-iran") {
		t.Fatalf("unexpected node status: code=%d body=%s", statusResp.StatusCode, string(statusBody))
	}

	// Fetch current config version.
	cfgResp, err := apiClient.Get(apiBase + "/config")
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	var cfgDoc struct {
		Version string `json:"version"`
		TOML    string `json:"toml"`
	}
	if err := json.NewDecoder(cfgResp.Body).Decode(&cfgDoc); err != nil {
		_ = cfgResp.Body.Close()
		t.Fatalf("decode config: %v", err)
	}
	_ = cfgResp.Body.Close()
	if cfgResp.StatusCode != http.StatusOK {
		t.Fatalf("get config failed: status=%d", cfgResp.StatusCode)
	}

	// Live valid reload: add iranTCPInReload port and verify traffic on it.
	validCfg2 := strings.Replace(
		cfgDoc.TOML,
		fmt.Sprintf("tunneled_ports = [%d, %d]", iranTCPIn, iranUDPIn),
		fmt.Sprintf("tunneled_ports = [%d, %d, %d]", iranTCPIn, iranUDPIn, iranTCPInReload),
		1,
	)
	validCfg2 = strings.Replace(
		validCfg2,
		fmt.Sprintf("%d = %d", iranTCPIn, tcpEchoPort),
		fmt.Sprintf("%d = %d\n%d = %d", iranTCPIn, tcpEchoPort, iranTCPInReload, tcpEchoPort),
		1,
	)
	validCfg2 = strings.Replace(
		validCfg2,
		fmt.Sprintf("%d = [\"tcp\"]", iranTCPIn),
		fmt.Sprintf("%d = [\"tcp\"]\n%d = [\"tcp\"]", iranTCPIn, iranTCPInReload),
		1,
	)
	putConfig := func(ver string, tomlText string) (int, []byte) {
		body, _ := json.Marshal(map[string]any{"version": ver, "toml": tomlText})
		req, err := http.NewRequest(http.MethodPut, apiBase+"/config", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", loginResp.CSRF)
		r, err := apiClient.Do(req)
		if err != nil {
			t.Fatalf("put config: %v", err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, b
	}

	code, body := putConfig(cfgDoc.Version, validCfg2)
	if code != http.StatusOK {
		t.Fatalf("valid live reload rejected: status=%d body=%s", code, string(body))
	}
	var updatedCfg struct {
		Version string `json:"version"`
	}
	_ = json.Unmarshal(body, &updatedCfg)

	if err := verifyTCPEcho(fmt.Sprintf("127.0.0.1:%d", iranTCPInReload), []byte("reloaded-port-payload")); err != nil {
		t.Fatalf("new reloaded port did not carry traffic: %v", err)
	}

	// Live invalid reload: must be rejected and preserve existing working ports.
	badCode, badBody := putConfig(updatedCfg.Version, validCfg2+"\ngarbage = [\n")
	if badCode < 400 || badCode >= 500 {
		t.Fatalf("invalid live reload was not rejected with 4xx: status=%d body=%s", badCode, string(badBody))
	}
	if err := verifyTCPEcho(fmt.Sprintf("127.0.0.1:%d", iranTCPIn), []byte("still-alive-after-bad-reload")); err != nil {
		t.Fatalf("existing port broke after rejected reload: %v", err)
	}

	// 5. Negative control: stop the destination TCP echo server and verify the
	// tunnel detects the dead destination (cannot return valid echoed data).
	stopTCPEcho()
	negErr := verifyTCPEcho(fmt.Sprintf("127.0.0.1:%d", iranTCPIn), []byte("must-fail-dead-backend"))
	if negErr == nil {
		t.Fatal("negative control failed: tunnel reported success after destination backend was stopped")
	}

	// 6. Clean stop.
	stopI()
	stopK()

	summary := map[string]any{
		"scenario":          "phase00-two-node-legacy-smoke",
		"tcp_bytes":         len(tcpPayload),
		"tcp_sha256":        sha256Hex(tcpPayload),
		"tcp_accepts":       tcpAccepts.Load(),
		"udp_bytes":         len(udpMsg),
		"negative_control":  negErr.Error(),
		"embedded_panel_ok": true,
	}
	b, _ := json.Marshal(summary)
	t.Logf("SMOKE_RESULT=%s", string(b))
}
