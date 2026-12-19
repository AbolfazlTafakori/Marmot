package native

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func identity(t *testing.T) (string, string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	save := func(typ string, b []byte) string {
		path := filepath.Join(dir, typ)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: b}), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	return save("CERTIFICATE", der), save("PRIVATE KEY", pk)
}
func TestTunnelMutualPin(t *testing.T) {
	a, ak := identity(t)
	b, bk := identity(t)
	other, _ := identity(t)
	if _, err := credentials(a, ak, a); err == nil {
		t.Fatal("own pin allowed")
	}
	for _, tc := range []struct {
		client, server string
		ok             bool
	}{{b, a, true}, {other, a, false}, {b, other, false}} {
		client, err := credentials(a, ak, tc.client)
		if err != nil {
			t.Fatal(err)
		}
		server, err := credentials(b, bk, tc.server)
		if err != nil {
			t.Fatal(err)
		}
		c, s := net.Pipe()
		deadline := time.Now().Add(2 * time.Second)
		_ = c.SetDeadline(deadline)
		_ = s.SetDeadline(deadline)
		done := make(chan error, 1)
		go func() { done <- tls.Server(s, server).HandshakeContext(t.Context()); _ = s.Close() }()
		err = tls.Client(c, client).HandshakeContext(t.Context())
		_ = c.Close()
		remote := <-done
		if (err == nil && remote == nil) != tc.ok {
			t.Fatal(err, remote)
		}
	}
}
