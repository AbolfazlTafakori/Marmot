package https

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marmot/internal/transport"
)

func TestHTTPSUpgrade(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	key, err := x509.MarshalPKCS8PrivateKey(srv.TLS.Certificates[0].PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	opts := map[string]any{"cert_file": write("cert", cert), "key_file": write("key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))}
	tr := Transport{}
	l, err := tr.Listen(t.Context(), transport.ListenConfig{Addr: netip.MustParseAddrPort("127.0.0.1:0"), Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ep := transport.Endpoint{Addr: netip.MustParseAddrPort(l.Addr().String())}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, bad := range []map[string]any{{"tls": false}, {"ca_pem": "invalid"}, {"ca_pem": string(cert), "sni": "invalid.example"}, {"ca_pem": string(cert), "path": "/wrong"}} {
		ep.Options = bad
		if c, e := tr.Dial(ctx, ep, netip.Addr{}); e == nil {
			_ = c.Close()
			t.Fatal("invalid handshake")
		}
	}
	ep.Options = map[string]any{"ca_pem": string(cert)}
	c, err := tr.Dial(ctx, ep, netip.MustParseAddr("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	cancel()
	s, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, conn := range []transport.Conn{s, c} {
		if err = conn.(interface{ SetDeadline(time.Time) error }).SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	payload := bytes.Repeat([]byte("marmot"), 16384)
	for _, pair := range [][2]transport.Conn{{s, c}, {c, s}} {
		done := make(chan error, 1)
		go func() { _, e := pair[0].Write(payload); done <- e }()
		dst := make([]byte, len(payload))
		if _, e := io.ReadFull(pair[1], dst); e != nil || !bytes.Equal(dst, payload) {
			t.Fatal("read", e)
		}
		if e := <-done; e != nil {
			t.Fatal(e)
		}
	}
}
