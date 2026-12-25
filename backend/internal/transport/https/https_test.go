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

func TestHTTP2CloseUnderBackpressure(t *testing.T) {
	tr := Transport{h2: true}
	opts, cert := testcert.Loopback(t)
	l, err := tr.Listen(t.Context(), transport.ListenConfig{Addr: netip.MustParseAddrPort("127.0.0.1:0"), Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ep := transport.Endpoint{Addr: netip.MustParseAddrPort(l.Addr().String()), Options: map[string]any{"ca_pem": string(cert)}}
	client, err := tr.Dial(t.Context(), ep, netip.Addr{})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	results := make(chan error, 2)
	go func() { _, e := server.Read(make([]byte, 1)); results <- e }()
	go func() {
		data := make([]byte, 64<<10)
		for {
			if _, e := server.Write(data); e != nil {
				results <- e
				return
			}
		}
	}()
	// Confirm the server is writing, then stop consuming the response.
	if _, err = io.ReadFull(client, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	go func() { _ = server.Close() }()
	timeout := time.After(2 * time.Second)
	for range 2 {
		select {
		case err := <-results:
			if err == nil {
				t.Fatal("unexpected success")
			}
		case <-timeout:
			t.Fatal("stalled stream did not release both directions")
		}
	}
	if _, err = server.Write([]byte("late")); err == nil {
		t.Fatal("write after close")
	}
}

// TestH2C runs cleartext HTTP/2 (h2c) with no TLS and no certificates.
func TestH2C(t *testing.T) {
	tr := Transport{h2: true}
	opts := map[string]any{"tls": false}
	l, err := tr.Listen(t.Context(), transport.ListenConfig{Addr: netip.MustParseAddrPort("127.0.0.1:0"), Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	// Plain HTTP/1.1 (the https carrier) refuses cleartext.
	if _, e := (Transport{}).Listen(t.Context(), transport.ListenConfig{Addr: netip.MustParseAddrPort("127.0.0.1:0"), Options: opts}); e == nil {
		t.Fatal("https accepted cleartext")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ep := transport.Endpoint{Addr: netip.MustParseAddrPort(l.Addr().String()), Options: opts}
	c, err := tr.Dial(ctx, ep, netip.Addr{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, conn := range []transport.Conn{s, c} {
		_ = conn.(interface{ SetDeadline(time.Time) error }).SetDeadline(time.Now().Add(4 * time.Second))
	}
	msg := []byte("cleartext h2c stream")
	go func() { _, _ = c.Write(msg) }()
	buf := make([]byte, len(msg))
	if _, e := io.ReadFull(s, buf); e != nil || !bytes.Equal(buf, msg) {
		t.Fatalf("%q %v", buf, e)
	}
}
