// Run from backend on Linux: go test -count=1 -v ../scripts/fleet_binary_test.go
// The remote process trusts only a temporary loopback test certificate in
// addition to the system roots. No host configuration or trust store changes.
package fleet_test

import (
	"bytes"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestFleetBinaries(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses process-local SSL_CERT_FILE on Linux")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "marmot")
	run := func(env []string, name string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), name, args...)
		cmd.Dir = "../backend"
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", name, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run(nil, "go", "build", "-o", bin, "./cmd/marmot")
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	defer fixture.Close()
	key, err := x509.MarshalPKCS8PrivateKey(fixture.TLS.Certificates[0].PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, b []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	ca := write("server.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: fixture.Certificate().Raw}))
	private := write("server.key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))
	type service struct{ cfg, host, pub string }
	prepare := func(id string) service {
		k := filepath.Join(dir, id+".key")
		pub := run(nil, bin, "keygen", "-out", k)
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		addr := l.Addr().String()
		cfg := fmt.Sprintf(`[node]
id=%q
identity_key_file=%q
[api]
listen=%q
data_dir=%q
tls_cert=%q
tls_key=%q
`, id, k, addr, filepath.Join(dir, id), ca, private)
		return service{write(id+".toml", []byte(cfg)), "https://" + addr, pub}
	}
	start := func(s service, target string) {
		cmd := exec.CommandContext(t.Context(), bin, "run", "-config", s.cfg)
		cmd.Env = append(os.Environ(), "MARMOT_FLEET_URL="+target, "SSL_CERT_FILE="+ca)
		var logs bytes.Buffer
		cmd.Stdout = &logs
		cmd.Stderr = &logs
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			if t.Failed() {
				t.Logf("service exit: %s", logs.String())
			}
		})
	}
	manager := prepare("manager")
	pass := rand.Text()
	run([]string{"MARMOT_ADMIN_PASSWORD=" + pass}, bin, "admin", "create", "-config", manager.cfg, "-username", "testowner", "-role", "owner")
	start(manager, "")
	client := fixture.Client()
	client.Timeout = 2 * time.Second
	client.Jar, _ = cookiejar.New(nil)
	deadline := time.Now().Add(10 * time.Second)
	for {
		res, err := client.Get(manager.host + "/readyz")
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == 200 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("manager did not start")
		}
		time.Sleep(100 * time.Millisecond)
	}
	var csrf string
	request := func(method, path string, data any, expected int, out any) {
		t.Helper()
		b, _ := json.Marshal(data)
		req, err := http.NewRequestWithContext(t.Context(), method, manager.host+"/api/v1"+path, bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", csrf)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != expected {
			t.Fatalf("%s returned %d", path, res.StatusCode)
		}
		if out != nil {
			if err := json.NewDecoder(res.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		} else {
			_, _ = io.Copy(io.Discard, res.Body)
		}
	}
	var login struct {
		Token string `json:"csrfToken"`
	}
	request("POST", "/auth/login", map[string]string{"username": "testowner", "password": pass}, 200, &login)
	csrf = login.Token
	for _, id := range []string{"remote-a", "remote-b"} {
		remote := prepare(id)
		request("POST", "/fleet", map[string]string{"id": id, "publicKey": remote.pub}, 204, nil)
		start(remote, manager.host)
	}
	deadline = time.Now().Add(12 * time.Second)
	for {
		var list struct {
			Nodes []struct {
				ID, State string
				Report    struct{ Running bool }
			}
		}
		request("GET", "/fleet", nil, 200, &list)
		if len(list.Nodes) == 2 && list.Nodes[0].ID == "remote-a" && list.Nodes[1].ID == "remote-b" && list.Nodes[0].State == "fresh" && list.Nodes[1].State == "fresh" && list.Nodes[0].Report.Running && list.Nodes[1].Report.Running {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected two live reporters: %+v", list)
		}
		time.Sleep(150 * time.Millisecond)
	}
}
