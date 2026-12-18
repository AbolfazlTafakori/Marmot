package https

import (
	"bytes"
	"context"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/testcert"

	"marmot/internal/transport"
)

func TestHTTPSUpgrade(t *testing.T) { testStream(t, Transport{}) }
func TestHTTP2Stream(t *testing.T)  { testStream(t, Transport{h2: true}) }
func testStream(t *testing.T, tr Transport) {
	opts, cert := testcert.Loopback(t)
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

// Cancel only after the POST has reached a real TLS server. This catches
// a blocked RoundTrip when a peer never sends response headers.
func TestHTTP2CancelBeforeHeaders(t *testing.T) {
	arrived := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(arrived)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	defer close(release)
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	ep := transport.Endpoint{Addr: netip.MustParseAddrPort(srv.Listener.Addr().String()), Options: map[string]any{"ca_pem": string(cert)}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		c, e := (Transport{h2: true}).Dial(ctx, ep, netip.Addr{})
		if c != nil {
			_ = c.Close()
		}
		done <- e
	}()
	select {
	case <-arrived:
	case err := <-done:
		t.Fatalf("dial returned early: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("POST not received")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled dial succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancel failed to unblock dial")
	}
}
