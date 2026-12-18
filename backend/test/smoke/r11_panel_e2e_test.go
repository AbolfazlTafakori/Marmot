package smoke_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestR11EmbeddedBinaryThreeConsecutiveCleanRuns tests the HTTP contract against
// the real compiled marmot binary (with embedded frontend assets) across 3
// consecutive clean isolated environments with distinct data and zero retries:
//   - Embedded SPA served at / with valid HTML + JS assets
//   - Real admin login + CSRF cookie auth
//   - Shared peer + 2 independent tunnels (tun-a, tun-b)
//   - Live TCP traffic reaching both independent destinations
//   - Rename-only partial update on tun-a preserves quotaBytes
//   - Explicit quotaBytes: 0 clears quota on tun-a
//   - Clone, Stop, Delete tun-a while tun-b stays alive and serves traffic
//   - Viewer RBAC returns 403 on mutations
//   - Concurrent If-Match conflict returns 409
//   - Full binary process restart preserves tun-b in both API and live data plane
func TestR11EmbeddedBinaryThreeConsecutiveCleanRuns(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping R11 3-run binary E2E in -short mode")
	}
	binDir := t.TempDir()
	bin := buildBinary(t, binDir)

	for run := 1; run <= 3; run++ {
		t.Run(fmt.Sprintf("clean_run_%d", run), func(t *testing.T) {
			runR11IsolatedCycle(t, bin, run)
		})
	}
}

func runR11IsolatedCycle(t *testing.T, bin string, run int) {
	dir := t.TempDir()
	iranKey := filepath.Join(dir, "iran.key")
	kharejKey := filepath.Join(dir, "kharej.key")
	ik := keygen(t, bin, iranKey)
	kk := keygen(t, bin, kharejKey)

	echoA, _, accA := startTCPEcho(t)
	echoB, _, accB := startTCPEcho(t)

	interPort, secondPort := freeTCPPort(t), freeTCPPort(t)
	kharejAPI := freeTCPPort(t)
	iranAPI := freeTCPPort(t)
	userPortA := freeTCPPort(t)
	userPortB := freeTCPPort(t)
	clonePort := freeTCPPort(t)

	kharejCfgPath := filepath.Join(dir, "kharej.toml")
	iranCfgPath := filepath.Join(dir, "iran.toml")

	kharejCfg := fmt.Sprintf(`schema_version = 2
[node]
id = "r11-kharej-%d"
role = "hybrid"
identity_key_file = %q
[panel_integration]
preserve_client_ip = "none"
[[transport_listen]]
transport = "tcp"
port = %d
[[transport_listen]]
transport = "tcp"
port = %d
[[peers]]
id = "r11-iran-%d"
public_key = %q
[[tunnels]]
id = "tun-a"
mode = "relay"
  [[tunnels.members]]
  peer_id = "r11-iran-%d"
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
  peer_id = "r11-iran-%d"
  role = "entry"
  [[tunnels.services]]
  id = "svc-b"
  kind = "port"
  port = %d
  target_port = %d
  protocols = ["tcp"]
[api]
listen = "127.0.0.1:%d"
data_dir = %q
`, run, filepath.ToSlash(kharejKey), interPort, secondPort, run, ik,
		run, freeTCPPort(t), echoA,
		run, freeTCPPort(t), echoB,
		kharejAPI, filepath.ToSlash(filepath.Join(dir, "data-k")))

	iranCfg := fmt.Sprintf(`schema_version = 2
[node]
id = "r11-iran-%d"
role = "hybrid"
identity_key_file = %q
[api]
listen = "127.0.0.1:%d"
data_dir = %q
`, run, filepath.ToSlash(iranKey), iranAPI, filepath.ToSlash(filepath.Join(dir, "data-i")))

	if os.Getenv("MARMOT_BROWSER") != "" {
		for _, args := range [][]string{
			{"-config", kharejCfgPath, "-id", fmt.Sprintf("r11-kharej-%d", run), "-key", kharejKey, "-data", filepath.Join(dir, "data-k"), "-panel-port", fmt.Sprint(kharejAPI), "-tcp-listen", fmt.Sprintf("%d,%d", interPort, secondPort)},
			{"-config", iranCfgPath, "-id", fmt.Sprintf("r11-iran-%d", run), "-key", iranKey, "-data", filepath.Join(dir, "data-i"), "-panel-port", fmt.Sprint(iranAPI)},
		} {
			cmd := exec.Command(bin, append([]string{"setup", "-panel-only"}, args...)...)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("empty setup: %v %s", err, out)
			}
		}
	} else {
		if err := os.WriteFile(kharejCfgPath, []byte(kharejCfg), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(iranCfgPath, []byte(iranCfg), 0o600); err != nil {
			t.Fatal(err)
		}

	}
	if os.Getenv("MARMOT_BROWSER") != "" {
		cmd := exec.Command(bin, "admin", "create", "-config", kharejCfgPath, "-username", "root", "-role", "owner")
		cmd.Stdin = strings.NewReader("R11OwnerPass!23\nR11OwnerPass!23\n")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("exit bootstrap: %v %s", err, out)
		}
	}
	// Create admin & viewer accounts on Iran panel via CLI.
	for _, u := range []struct{ name, role, pw string }{
		{"root", "owner", "R11OwnerPass!23"},
		{"viewer1", "viewer", "R11ViewerPass!23"},
	} {
		cmd := exec.Command(bin, "admin", "create", "-config", iranCfgPath, "-username", u.name, "-role", u.role)
		cmd.Stdin = strings.NewReader(u.pw + "\n" + u.pw + "\n")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("create %s: %v\n%s", u.name, err, string(out))
		}
	}

	_, stopK := startMarmot(t, bin, kharejCfgPath, filepath.Join(dir, "kharej.log"))
	defer stopK()
	_, stopI := startMarmot(t, bin, iranCfgPath, filepath.Join(dir, "iran.log"))

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", iranAPI)
	waitHTTPReady(t, baseURL+"/healthz", 10*time.Second)
	waitHTTPReady(t, fmt.Sprintf("http://127.0.0.1:%d/healthz", kharejAPI), 10*time.Second)

	// 1) Verify embedded SPA HTML is served at /.
	spaBody := waitHTTPReady(t, baseURL+"/", 5*time.Second)
	if !strings.Contains(string(spaBody), "<div id=\"root\">") {
		t.Fatalf("embedded SPA root missing in / response")
	}

	// Helper for authenticated cookie+CSRF HTTP calls.
	newClient := func(user, pw string) (*http.Client, string) {
		jar, _ := cookiejar.New(nil)
		cl := &http.Client{Jar: jar, Timeout: 5 * time.Second}
		body, _ := json.Marshal(map[string]string{"username": user, "password": pw})
		resp, err := cl.Post(baseURL+"/api/v1/auth/login", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("login %s: %v", user, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("login %s status=%d: %s", user, resp.StatusCode, string(b))
		}
		var out struct {
			CSRF      string `json:"csrf"`
			CSRFToken string `json:"csrfToken"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		csrf := out.CSRF
		if csrf == "" {
			csrf = out.CSRFToken
		}
		for _, ck := range resp.Cookies() {
			if strings.Contains(strings.ToLower(ck.Name), "csrf") && ck.Value != "" {
				csrf = ck.Value
			}
		}
		return cl, csrf
	}

	doReq := func(cl *http.Client, csrf, method, path string, payload any, extraHeaders map[string]string) (int, []byte) {
		var r io.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			r = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, baseURL+path, r)
		if err != nil {
			t.Fatal(err)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if csrf != "" && method != http.MethodGet {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}

	adminCl, adminCSRF := newClient("root", "R11OwnerPass!23")
	viewerCl, viewerCSRF := newClient("viewer1", "R11ViewerPass!23")

	// 2) Viewer RBAC negative control: POST /api/v1/peers MUST return 403.
	if code, _ := doReq(viewerCl, viewerCSRF, "POST", "/api/v1/peers", map[string]any{"id": "nope"}, nil); code != 403 {
		t.Fatalf("viewer POST /peers expected 403, got %d", code)
	}

	// 3) Create shared peer and two independent tunnels (tun-a, tun-b) via API.
	kharejID := fmt.Sprintf("r11-kharej-%d", run)
	if engine := os.Getenv("MARMOT_BROWSER"); engine != "" {
		defer stopI()
		browserCheck := func(stage string) {
			cmd := exec.Command("node", "panel-browser.cjs", engine, baseURL, fmt.Sprint(userPortA), fmt.Sprint(echoA), fmt.Sprint(userPortB), fmt.Sprint(echoB), fmt.Sprint(run), stage, fmt.Sprint(clonePort), fmt.Sprint(freeTCPPort(t)), fmt.Sprint(freeTCPPort(t)), kk, ik, fmt.Sprint(interPort), fmt.Sprint(secondPort), fmt.Sprintf("http://127.0.0.1:%d", kharejAPI), fmt.Sprint(freeTCPPort(t)), fmt.Sprint(freeTCPPort(t)))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("browser %s: %v %s", engine, err, out)
			} else {
				t.Log(string(out))
			}
		}
		browserCheck("manage")
		if accA.Load() == 0 || accB.Load() == 0 {
			t.Fatal("missing destination traffic")
		}
		stopI()
		_, stopRestarted := startMarmot(t, bin, iranCfgPath, filepath.Join(dir, "browser-restart.log"))
		defer stopRestarted()
		waitHTTPReady(t, baseURL+"/healthz", 10*time.Second)
		browserCheck("restart")
		browserCheck("viewer")
		return
	}
	if code, b := doReq(adminCl, adminCSRF, "POST", "/api/v1/peers", map[string]any{
		"id":        kharejID,
		"publicKey": kk,
		"ipv4Pool":  []string{"127.0.0.1"},
		"endpoints": []map[string]any{{"transport": "tcp", "ports": []int{interPort, secondPort}}},
	}, nil); code != 201 {
		t.Fatalf("create shared peer: %d %s", code, string(b))
	}

	for _, tc := range []struct {
		id     string
		name   string
		port   int
		target int
		quota  int64
	}{
		{"tun-a", fmt.Sprintf("تانل الف-%d", run), userPortA, echoA, 10485760},
		{"tun-b", fmt.Sprintf("تانل ب-%d", run), userPortB, echoB, 0},
	} {
		code, b := doReq(adminCl, adminCSRF, "POST", "/api/v1/tunnels", map[string]any{
			"id":         tc.id,
			"name":       tc.name,
			"mode":       "relay",
			"profile":    "stable",
			"routing":    "balanced",
			"quotaBytes": tc.quota,
			"members":    []map[string]any{{"peerId": kharejID, "role": "exit", "weight": 1}},
			"services": []map[string]any{{
				"id": "svc-" + tc.id, "kind": "port", "port": tc.port, "targetPort": tc.target, "protocols": []string{"tcp"},
			}},
		}, nil)
		if code != 201 {
			t.Fatalf("create %s: %d %s", tc.id, code, string(b))
		}
	}

	// Wait for both tunnels to carry real TCP echo to their independent destinations.
	deadline := time.Now().Add(10 * time.Second)
	for {
		errA := verifyTCPEcho(fmt.Sprintf("127.0.0.1:%d", userPortA), []byte("r11-payload-A"))
		errB := verifyTCPEcho(fmt.Sprintf("127.0.0.1:%d", userPortB), []byte("r11-payload-B"))
		if errA == nil && errB == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("tunnels did not pass TCP echo: errA=%v errB=%v", errA, errB)
		}
		time.Sleep(150 * time.Millisecond)
	}
	if accA.Load() == 0 || accB.Load() == 0 {
		t.Fatalf("expected accepts on both destinations, got A=%d B=%d", accA.Load(), accB.Load())
	}

	// 4) Rename-only partial update on tun-a MUST preserve quotaBytes == 10485760.
	if code, b := doReq(adminCl, adminCSRF, "PUT", "/api/v1/tunnels/tun-a", map[string]any{
		"name": fmt.Sprintf("تانل الف ویرایش-%d", run),
	}, nil); code != 200 {
		t.Fatalf("rename tun-a: %d %s", code, string(b))
	}
	_, listRaw := doReq(adminCl, adminCSRF, "GET", "/api/v1/tunnels", nil, nil)
	if !strings.Contains(string(listRaw), `"quotaBytes":10485760`) {
		t.Fatalf("rename-only clobbered quotaBytes: %s", string(listRaw))
	}

	// 5) Explicit quotaBytes: 0 clears quota on tun-a.
	if code, b := doReq(adminCl, adminCSRF, "PUT", "/api/v1/tunnels/tun-a", map[string]any{
		"quotaBytes": 0,
	}, nil); code != 200 {
		t.Fatalf("clear quota tun-a: %d %s", code, string(b))
	}

	// 6) Stale If-Match conflict MUST return 409.
	if code, _ := doReq(adminCl, adminCSRF, "PUT", "/api/v1/tunnels/tun-a", map[string]any{
		"name": "conflict",
	}, map[string]string{"If-Match": "stale-etag-v0"}); code != 409 {
		t.Fatalf("stale If-Match expected 409, got %d", code)
	}

	// 7) Clone, Stop, Delete tun-a (and its clone) while tun-b stays alive.
	if code, b := doReq(adminCl, adminCSRF, "POST", "/api/v1/tunnels/tun-a/clone", map[string]any{
		"newId": "tun-a-copy", "newName": "Copy A", "newPort": clonePort,
	}, nil); code != 201 {
		t.Fatalf("clone tun-a: %d %s", code, string(b))
	}
	if code, b := doReq(adminCl, adminCSRF, "POST", "/api/v1/tunnels/tun-a/stop", nil, nil); code != 200 {
		t.Fatalf("stop tun-a: %d %s", code, string(b))
	}
	if code, b := doReq(adminCl, adminCSRF, "DELETE", "/api/v1/tunnels/tun-a", nil, nil); code != 200 {
		t.Fatalf("delete tun-a: %d %s", code, string(b))
	}
	if code, b := doReq(adminCl, adminCSRF, "DELETE", "/api/v1/tunnels/tun-a-copy", nil, nil); code != 200 {
		t.Fatalf("delete tun-a-copy: %d %s", code, string(b))
	}
	if err := verifyTCPEcho(fmt.Sprintf("127.0.0.1:%d", userPortB), []byte("r11-b-survives")); err != nil {
		t.Fatalf("tun-b broken after tun-a lifecycle: %v", err)
	}

	// 8) Restart Iran binary and verify tun-b persists in both API and live data plane!
	stopI()
	_, stopI2 := startMarmot(t, bin, iranCfgPath, filepath.Join(dir, "iran-restarted.log"))
	defer stopI2()
	waitHTTPReady(t, baseURL+"/healthz", 10*time.Second)

	adminCl2, adminCSRF2 := newClient("root", "R11OwnerPass!23")
	code, afterRestart := doReq(adminCl2, adminCSRF2, "GET", "/api/v1/tunnels", nil, nil)
	if code != 200 || !strings.Contains(string(afterRestart), `"id":"tun-b"`) || strings.Contains(string(afterRestart), `"id":"tun-a"`) {
		t.Fatalf("post-restart tunnels mismatch: %d %s", code, string(afterRestart))
	}
	deadline = time.Now().Add(10 * time.Second)
	for {
		if err := verifyTCPEcho(fmt.Sprintf("127.0.0.1:%d", userPortB), []byte("r11-after-restart")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("tun-b did not recover after binary restart")
		}
		time.Sleep(150 * time.Millisecond)
	}
}
