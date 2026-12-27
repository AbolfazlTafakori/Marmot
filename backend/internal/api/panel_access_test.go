package api

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/store"
	"marmot/internal/testcert"
)

func accessCall(t *testing.T, c *client, path, method, rev string, body any, want int) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, c.f.ts.URL+"/api/v1/config"+path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(csrfHeader, c.csrf)
	req.Header.Set("If-Match", rev)
	req.Header.Set("X-Forwarded-For", "192.0.2.1")
	res, err := c.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != want {
		t.Fatalf("%s %s got %d expected %d", method, path, res.StatusCode, want)
	}
}
func TestPanelAccessRoles(t *testing.T) {
	f := newFixture(t)
	o := f.login("root", ownerPassword)
	f.addAdmin("tech", ownerPassword, store.RoleOperator)
	f.addAdmin("reader", ownerPassword, store.RoleViewer)
	op := f.login("tech", ownerPassword)
	v := f.login("reader", ownerPassword)
	b, _ := os.ReadFile(f.cfgPath)
	rev := config.Version(b)
	doc, _ := readTree(b)
	asTable(doc["api"])["base_path"] = "/trial"
	next, _ := encodeTree(doc)
	f.srv.saveHistorySnapshot(next)
	raw := configDocument{TOML: string(next), Version: rev}
	roll := map[string]any{"version": config.Version(next)}
	for _, c := range []*client{op, v} {
		accessCall(t, c, "", "PUT", rev, raw, 403)
		accessCall(t, c, "/rollback", "POST", rev, roll, 403)
		sectionCall(t, c, "PUT", "security", rev, map[string]any{"values": map[string]any{"base_path": "/trial"}}, 403)
	}
	old := f.node.Config()
	nextCfg := *old
	nextCfg.Alerts.WebhookURL = "https://example.invalid"
	for _, section := range []string{"alerts", "entry_failover"} {
		if section == "entry_failover" {
			nextCfg = *old
			nextCfg.EntryFailover = []config.EntryFailover{{Name: "test.invalid"}}
		}
		request, _ := http.NewRequest("PUT", f.ts.URL, nil)
		admin := &store.Admin{Role: store.RoleOperator}
		var e *apiError
		if !errors.As(checkAccess(request, &authCtx{admin: admin}, old, &nextCfg), &e) || e.status != 403 || !bytes.Contains([]byte(e.msg), []byte(section)) {
			t.Fatal(section)
		}
	}
	accessCall(t, o, "", "PUT", "", configDocument{TOML: raw.TOML}, 428)
	accessCall(t, o, "/rollback", "POST", "", roll, 428)
	accessCall(t, o, "/sections/security", "POST", rev, map[string]any{"values": map[string]any{"allow_ips": []string{"192.0.2.1"}}}, 422)
	sectionCall(t, o, "POST", "security", rev, map[string]any{"values": map[string]any{"require_totp": true}}, 422)
	sectionCall(t, o, "GET", "security", "", nil, 200)
	accessCall(t, o, "/rollback", "POST", rev, roll, 200)
	if f.node.Config().API.BasePath != "/trial" {
		t.Fatal("owner rollback")
	}
}

func TestPanelAccessTimeoutAndRestart(t *testing.T) {
	for _, restart := range []bool{false, true} {
		f := newFixture(t)
		o := f.login("root", ownerPassword)
		if os.Getenv("TEST_FULL_WINDOW") == "" {
			f.srv.accessWindow = 450 * time.Millisecond
		}
		raw, _ := os.ReadFile(f.cfgPath)
		doc, _ := readTree(raw)
		asTable(doc["api"])["allow_ips"] = []string{"127.0.0.1"}
		settings := asTable(doc["telemetry"])
		settings["log_level"] = "warn"
		doc["telemetry"] = settings
		b, _ := encodeTree(doc)
		accessCall(t, o, "", "PUT", config.Version(raw), configDocument{TOML: string(b), Version: config.Version(raw)}, 200)
		if len(f.node.Config().API.AllowIPs) == 0 {
			t.Fatal("no provisional change")
		}
		sectionCall(t, o, "PUT", "telemetry", config.Version(b), map[string]any{"values": map[string]string{"log_level": "debug"}}, 409)
		if restart {
			f.srv.cfgMu.Lock()
			f.srv.accessDeadline = time.Time{}
			f.srv.cfgMu.Unlock()
			if ok, err := RecoverConfigFile(f.cfgPath); err != nil || !ok {
				t.Fatal("startup recovery", err)
			}
		} else {
			limit := time.Now().Add(66 * time.Second)
			for len(f.node.Config().API.AllowIPs) != 0 && time.Now().Before(limit) {
				time.Sleep(20 * time.Millisecond)
			}
			if len(f.node.Config().API.AllowIPs) != 0 {
				t.Fatal("timeout failed")
			}
		}
		current, err := config.LoadFile(f.cfgPath)
		if err != nil || len(current.Config.API.AllowIPs) != 0 || current.Config.Telemetry.LogLevel != "warn" {
			t.Fatal("access-only recovery failed")
		}
	}
}
func TestPanelAccessTLS(t *testing.T) {
	f := newFixture(t)
	o := f.login("root", ownerPassword)
	b, _ := os.ReadFile(f.cfgPath)
	probe := func(values map[string]any, status int) {
		sectionCall(t, o, "POST", "security", config.Version(b), map[string]any{"values": values}, status)
	}
	probe(map[string]any{"listen": "0.0.0.0:7432"}, 422)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	probe(map[string]any{"listen": ln.Addr().String()}, 422)
	pair, _ := testcert.Loopback(t)
	probe(map[string]any{"tls_cert": pair["cert_file"], "tls_key": pair["key_file"]}, 200)
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "different.key")
	if err = os.WriteFile(other, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	probe(map[string]any{"tls_cert": pair["cert_file"], "tls_key": other}, 422)
	if err := checkPair(pair["cert_file"].(string), pair["key_file"].(string), "wrong.invalid", true); err != nil {
		t.Fatal("hostname mismatch is advisory", err)
	}
}

func TestPanelDomainPreview(t *testing.T) {
	f := newFixture(t)
	o := f.login("root", ownerPassword)
	raw, _ := os.ReadFile(f.cfgPath)
	pub, key, _ := ed25519.GenerateKey(nil)
	issue := func(expires time.Time) map[string]any {
		template := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{"panel.example.com"}, NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: expires}
		cert, err := x509.CreateCertificate(nil, template, template, pub, key)
		if err != nil {
			t.Fatal(err)
		}
		der, _ := x509.MarshalPKCS8PrivateKey(key)
		dir := t.TempDir()
		save := func(n, kind string, b []byte) string {
			p := filepath.Join(dir, n)
			if err := os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b}), 0600); err != nil {
				t.Fatal(err)
			}
			return p
		}
		return map[string]any{"tls_cert": save("panel.pem", "CERTIFICATE", cert), "tls_key": save("key.pem", "PRIVATE KEY", der)}
	}
	probe := func(vals map[string]any, want int) map[string]any {
		return sectionCall(t, o, "POST", "security", config.Version(raw), map[string]any{"values": vals}, want)
	}
	good := issue(time.Now().Add(time.Hour))
	r := probe(good, 200)
	if r["hostnameMismatch"] != true || !strings.Contains(fmt.Sprint(r["panelURL"]), "https://panel.example.com:") || !strings.Contains(fmt.Sprint(r["certificateNames"]), "panel.example.com") {
		t.Fatal("missing certificate preview")
	}
	old := issue(time.Now().Add(-time.Hour))
	expired := probe(old, 422)
	other, _ := testcert.Loopback(t)
	good["tls_key"] = other["key_file"]
	mismatch := probe(good, 422)
	good["tls_key"] = filepath.Join(t.TempDir(), "missing")
	missing := probe(good, 422)
	if fmt.Sprint(expired) == fmt.Sprint(missing) || fmt.Sprint(mismatch) == fmt.Sprint(missing) || fmt.Sprint(expired) == fmt.Sprint(mismatch) {
		t.Fatal("indistinct certificate errors")
	}
	x := *f.node.Config()
	x.API.TLSKey = old["tls_key"].(string)
	x.API.TLSCert = old["tls_cert"].(string)
	next := x
	next.API.AllowIPs = []string{"127.0.0.1"}
	req, _ := http.NewRequest("PUT", f.ts.URL, nil)
	req.RemoteAddr = "127.0.0.1:1000"
	if err := checkAccess(req, &authCtx{admin: &store.Admin{Role: store.RoleOwner}}, &x, &next); err != nil {
		t.Fatal(err)
	}
}
func TestRawBodyPrecondition(t *testing.T) {
	f := newFixture(t)
	o := f.login("root", ownerPassword)
	raw, _ := os.ReadFile(f.cfgPath)
	v := config.Version(raw)
	for _, tc := range []struct {
		head, body string
		status     int
	}{{"", "", 428}, {"", "bad", 409}, {v, "bad", 409}, {"bad", v, 409}, {"", v, 200}} {
		accessCall(t, o, "", "PUT", tc.head, configDocument{TOML: string(raw), Version: tc.body}, tc.status)
	}
}
