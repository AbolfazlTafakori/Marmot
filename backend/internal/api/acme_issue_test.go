package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/store"
)

func TestCertificateRoles(t *testing.T) {
	f := newFixture(t)
	path := "/api/v1/node/certificates"
	for _, role := range []store.Role{store.RoleViewer, store.RoleOperator, store.RoleOwner} {
		f.addAdmin(string(role), ownerPassword, role)
		c := f.login(string(role), ownerPassword)
		get, post := 403, 403
		if role == store.RoleOwner {
			get, post = 200, 422
		}
		if c.do("GET", path, nil, nil) != get || c.do("POST", path, map[string]string{"action": "issue"}, nil) != post {
			t.Fatal(role)
		}
	}
	c := f.login("root", ownerPassword)
	if c.do("POST", path, map[string]any{"action": "issue", "domain": "host.example", "method": "http-01", "consent": true}, nil) != 409 {
		t.Fatal("staging bypass")
	}
}
func TestLocalIssuer(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(9), Subject: pkix.Name{CommonName: "local test"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(2, 0, 0)}
	raw, _ := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	ca, _ = x509.ParseCertificate(raw)
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	var host string
	var valid atomic.Bool
	var issued []byte
	var nonce atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Replay-Nonce", fmt.Sprint(nonce.Add(1)))
		w.Header().Set("Content-Type", "application/json")
		send := func(code int, msg string) {
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(json.RawMessage(strings.ReplaceAll(msg, "HOST", host)))
		}
		switch r.URL.Path {
		case "/dir":
			send(200, `{"newNonce":"HOST/nonce","newAccount":"HOST/account","newOrder":"HOST/orders"}`)
		case "/nonce":
			w.WriteHeader(200)
		case "/account":
			w.Header().Set("Location", host+"/kid")
			send(201, `{"status":"valid"}`)
		case "/orders":
			w.Header().Set("Location", host+"/order")
			send(201, `{"status":"pending","authorizations":["HOST/auth"],"finalize":"HOST/final"}`)
		case "/auth":
			if valid.Load() {
				send(200, `{"status":"valid","identifier":{"type":"dns","value":"demo.example"}}`)
			} else {
				send(200, `{"status":"pending","identifier":{"type":"dns","value":"demo.example"},"challenges":[{"type":"http-01","status":"pending","url":"HOST/verify","token":"verify"}]}`)
			}
		case "/verify":
			for _, path := range []string{"/private", "/.well-known/acme-challenge/verify"} {
				q, _ := http.NewRequest("GET", "http://"+addr+path, nil)
				q.Host = "demo.example"
				res, e := http.DefaultClient.Do(q)
				if e != nil {
					t.Error("challenge offline")
					return
				}
				b, _ := io.ReadAll(res.Body)
				res.Body.Close()
				if path == "/private" && res.StatusCode != 404 || path != "/private" && !strings.HasPrefix(string(b), "verify.") {
					t.Error("challenge isolation")
					return
				}
			}
			valid.Store(true)
			send(200, `{"type":"http-01","status":"valid","url":"HOST/verify","token":"verify"}`)
		case "/order":
			w.Header().Set("Location", host+"/order")
			send(200, `{"status":"ready","finalize":"HOST/final"}`)
		case "/final":
			var env struct{ Payload string }
			_ = json.NewDecoder(r.Body).Decode(&env)
			decoded, _ := base64.RawURLEncoding.DecodeString(env.Payload)
			var p struct{ CSR string }
			_ = json.Unmarshal(decoded, &p)
			der, _ := base64.RawURLEncoding.DecodeString(p.CSR)
			csr, e := x509.ParseCertificateRequest(der)
			if e != nil {
				t.Error("invalid CSR")
				return
			}
			leaf := &x509.Certificate{SerialNumber: big.NewInt(10), DNSNames: csr.DNSNames, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(0, 3, 0)}
			issued, _ = x509.CreateCertificate(rand.Reader, leaf, ca, csr.PublicKey, key)
			w.Header().Set("Location", host+"/order")
			send(200, `{"status":"valid","certificate":"HOST/cert"}`)
		case "/cert":
			w.Header().Set("Content-Type", "application/pem-certificate-chain")
			_ = pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: issued})
		default:
			t.Error("unexpected request", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	host = server.URL
	dir := t.TempDir()
	e := certificateIssuer{directory: host + "/dir", folder: dir, httpAddress: addr, roots: pool}
	plan := certPlan{Domain: "demo.example", Method: "http-01"}
	data, end, problem := e.obtain(t.Context(), plan, false)
	if problem != "" || !valid.Load() || len(data) == 0 || end.Before(now) {
		t.Fatal("local ACME", problem)
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal("leaked listener")
	}
	l.Close()
	file := filepath.Join(dir, "active.pem")
	if writeFileAtomic(file, data) != nil {
		t.Fatal("save")
	}
	if _, err := inspectPair(file, file, true); err != nil {
		t.Fatal(err)
	}
	e.directory = host + "/dir"
	e.roots = x509.NewCertPool()
	if _, _, err := e.obtain(t.Context(), plan, false); err == "" {
		t.Fatal("unknown root")
	}
	b, _ := os.ReadFile(file)
	if string(b) != string(data) {
		t.Fatal("previous bundle lost")
	}
}
