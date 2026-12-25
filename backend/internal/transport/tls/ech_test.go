package tls

import (
	"bytes"
	"context"
	stdtls "crypto/tls"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	utls "github.com/refraction-networking/utls"

	"marmot/internal/transport"
)

// recorder taps every byte written to the wire so a test can inspect the
// cleartext ClientHello.
type recorder struct {
	net.Conn
	mu  sync.Mutex
	buf bytes.Buffer
}

func (r *recorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	r.buf.Write(p)
	r.mu.Unlock()
	return r.Conn.Write(p)
}

func (r *recorder) written() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]byte(nil), r.buf.Bytes()...)
}

const (
	echInnerSNI   = "inner-secret.example"
	echPublicName = "cover.example"
)

// handshake runs a client Client() against a stdlib TLS server over an
// in-memory pipe, returning the client connection and the bytes the client
// put on the wire. serverOpts configures the server (certificate, ECH keys);
// clientOpts configures the dialer (sni, ech).
func handshake(t *testing.T, serverOpts, clientOpts map[string]any) (*utls.UConn, []byte, error) {
	t.Helper()
	cConn, sConn := net.Pipe()
	tap := &recorder{Conn: cConn}
	srvConf, err := ServerConfig(serverOpts, []string{"http/1.1"})
	if err != nil {
		t.Fatalf("server config: %v", err)
	}
	srv := stdtls.Server(sConn, srvConf)
	srvErr := make(chan error, 1)
	go func() {
		_ = srv.SetDeadline(time.Now().Add(5 * time.Second))
		err := srv.Handshake()
		srvErr <- err
		if err == nil {
			// Drain so the client's post-handshake isn't blocked.
			go func() { _, _ = srv.Read(make([]byte, 1)) }()
		}
	}()
	_ = tap.SetDeadline(time.Now().Add(5 * time.Second))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	uc, cErr := Client(ctx, tap, clientOpts, nil)
	<-srvErr
	return uc, tap.written(), cErr
}

// TestECHHidesInnerSNI is the core evidence: with ECH on, the real server
// name is encrypted, so it never appears in the cleartext ClientHello, while
// the cover (public) name does. The no-ECH control shows the same inner name
// would otherwise be sent in the clear — proving the check is meaningful.
func TestECHHidesInnerSNI(t *testing.T) {
	list, key, err := GenerateECHKey(echPublicName)
	if err != nil {
		t.Fatal(err)
	}
	serverOpts := map[string]any{"sni": "localhost", "ech": list, "ech_key": key}
	clientOpts := map[string]any{"sni": echInnerSNI, "ech": list}

	uc, wire, err := handshake(t, serverOpts, clientOpts)
	if err != nil {
		t.Fatalf("ECH handshake failed: %v", err)
	}
	defer uc.Close()
	if !uc.ConnectionState().ECHAccepted {
		t.Fatal("ECH was not accepted by the server")
	}
	if bytes.Contains(wire, []byte(echInnerSNI)) {
		t.Fatalf("inner SNI %q leaked in cleartext ClientHello", echInnerSNI)
	}
	if !bytes.Contains(wire, []byte(echPublicName)) {
		t.Fatalf("cover name %q not present as outer SNI", echPublicName)
	}

	// Control: without ECH the inner name is sent in the clear.
	_, plainWire, err := handshake(t,
		map[string]any{"sni": "localhost"},
		map[string]any{"sni": echInnerSNI})
	if err != nil {
		t.Fatalf("plain handshake failed: %v", err)
	}
	if !bytes.Contains(plainWire, []byte(echInnerSNI)) {
		t.Fatal("control: inner SNI should be cleartext without ECH; test is not meaningful")
	}
}

// TestECHConfigWireFormat checks the ECHConfigList we build round-trips
// through its own single-config extractor with the expected shapes.
func TestECHConfigWireFormat(t *testing.T) {
	list, key, err := GenerateECHKey(echPublicName)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := echServerKeys(map[string]any{"ech": list, "ech_key": key})
	if err != nil {
		t.Fatalf("server keys: %v", err)
	}
	if len(keys) != 1 || len(keys[0].PrivateKey) != 32 {
		t.Fatalf("want one key with 32-byte X25519 private key, got %d keys", len(keys))
	}
	if cl, err := clientECHConfigList(map[string]any{"ech": list}); err != nil || cl == nil {
		t.Fatalf("client config list: %v", err)
	}
}

// TestECHOptionErrors checks that malformed or half-configured ECH is
// rejected rather than silently ignored.
func TestECHOptionErrors(t *testing.T) {
	for name, opts := range map[string]map[string]any{
		"key without config": {"ech_key": "AAAA"},
		"config without key": {"ech": "AAAA"},
		"bad base64":         {"ech": "!!!", "ech_key": "AAAA"},
	} {
		if _, err := echServerKeys(opts); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if _, err := clientECHConfigList(map[string]any{"ech": "not-base64!!"}); err == nil {
		t.Error("client: expected base64 error")
	}
}

// TestECHEndToEndSocket drives ECH through the registered Transport over a
// real loopback socket, covering the Listen/Dial glue, not just the config.
func TestECHEndToEndSocket(t *testing.T) {
	list, key, err := GenerateECHKey(echPublicName)
	if err != nil {
		t.Fatal(err)
	}
	tr := Transport{}
	l, err := tr.Listen(t.Context(), transport.ListenConfig{
		Addr:    netip.MustParseAddrPort("127.0.0.1:0"),
		Options: map[string]any{"sni": "localhost", "ech": list, "ech_key": key},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	accepted := make(chan error, 1)
	go func() {
		s, err := l.Accept()
		if err != nil {
			accepted <- err
			return
		}
		if hs, ok := s.(interface{ Handshake() error }); ok {
			accepted <- hs.Handshake()
		} else {
			accepted <- nil
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ep := transport.Endpoint{
		Addr:    netip.MustParseAddrPort(l.Addr().String()),
		Options: map[string]any{"sni": echInnerSNI, "ech": list},
	}
	c, err := tr.Dial(ctx, ep, netip.Addr{})
	if err != nil {
		t.Fatalf("ECH dial over socket failed: %v", err)
	}
	defer c.Close()
	if err := <-accepted; err != nil {
		t.Fatalf("server handshake: %v", err)
	}
	if !c.(*utls.UConn).ConnectionState().ECHAccepted {
		t.Fatal("ECH not accepted over real socket")
	}
}
