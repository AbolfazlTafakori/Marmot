package native

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marmot/internal/serviceprofile"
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

// TestReverseConnector checks a reverse direct-tls link: the server role
// dials out and the client role listens, with mutual certificate pinning.
func TestReverseConnector(t *testing.T) {
	a, ak := identity(t) // client identity
	b, bk := identity(t) // server identity
	clientCfg, err := credentials(a, ak, b)
	if err != nil {
		t.Fatal(err)
	}
	serverCfg, err := credentials(b, bk, a)
	if err != nil {
		t.Fatal(err)
	}
	// A free loopback port the reversed server will dial and the client binds.
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probe.Addr().String()
	_ = probe.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := serviceprofile.Profile{Mode: "direct-tls", Role: "client", Reverse: true, Addr: addr, Local: "10.0.0.1", Peer: "10.0.0.2", Device: "mt0", MTU: 1400}
	server := serviceprofile.Profile{Mode: "direct-tls", Role: "server", Reverse: true, Addr: addr, Local: "10.0.0.2", Peer: "10.0.0.1", Device: "mt0", MTU: 1400}
	listen, lc, err := connector(ctx, client, clientCfg) // the client listens
	if err != nil {
		t.Fatal(err)
	}
	if lc != nil {
		defer func() { _ = lc.Close() }()
	}
	dial, _, err := connector(ctx, server, serverCfg) // the server dials
	if err != nil {
		t.Fatal(err)
	}
	type res struct {
		c   io.ReadWriteCloser
		err error
	}
	got := make(chan res, 1)
	go func() { c, e := listen(); got <- res{c, e} }()
	time.Sleep(50 * time.Millisecond)
	dc, err := dial()
	if err != nil {
		t.Fatalf("reverse dial: %v", err)
	}
	defer func() { _ = dc.Close() }()
	lr := <-got
	if lr.err != nil {
		t.Fatalf("reverse listen: %v", lr.err)
	}
	defer func() { _ = lr.c.Close() }()
	go func() { _, _ = dc.Write([]byte("reverse")) }()
	buf := make([]byte, 7)
	if _, err := io.ReadFull(lr.c, buf); err != nil || string(buf) != "reverse" {
		t.Fatalf("%q %v", buf, err)
	}
}

// TestDirectWS checks a direct-ws link: pinned TLS, then a WebSocket upgrade,
// carrying data both ways.
func TestDirectWS(t *testing.T) {
	a, ak := identity(t)
	b, bk := identity(t)
	clientCfg, err := credentials(a, ak, b)
	if err != nil {
		t.Fatal(err)
	}
	serverCfg, err := credentials(b, bk, a)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probe.Addr().String()
	_ = probe.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	server := serviceprofile.Profile{Mode: "direct-ws", Role: "server", Addr: addr, ServerName: "cdn.example", Path: "/stream", Local: "10.0.0.1", Peer: "10.0.0.2", Device: "mt0", MTU: 1400}
	client := serviceprofile.Profile{Mode: "direct-ws", Role: "client", Addr: addr, ServerName: "cdn.example", Path: "/stream", Local: "10.0.0.2", Peer: "10.0.0.1", Device: "mt0", MTU: 1400}
	if err := server.Validate("marmot-tun@x"); err != nil {
		t.Fatal("server profile:", err)
	}
	accept, lc, err := connector(ctx, server, serverCfg)
	if err != nil {
		t.Fatal(err)
	}
	if lc != nil {
		defer func() { _ = lc.Close() }()
	}
	dial, _, err := connector(ctx, client, clientCfg)
	if err != nil {
		t.Fatal(err)
	}
	type res struct {
		c   io.ReadWriteCloser
		err error
	}
	got := make(chan res, 1)
	go func() { c, e := accept(); got <- res{c, e} }()
	time.Sleep(50 * time.Millisecond)
	cc, err := dial()
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer func() { _ = cc.Close() }()
	sr := <-got
	if sr.err != nil {
		t.Fatalf("ws accept: %v", sr.err)
	}
	defer func() { _ = sr.c.Close() }()
	// Both directions, including a frame over the 125-byte short-length edge.
	big := make([]byte, 4000)
	for i := range big {
		big[i] = byte(i)
	}
	for _, d := range [][2]io.ReadWriteCloser{{cc, sr.c}, {sr.c, cc}} {
		go func() { _, _ = d[0].Write(big) }()
		buf := make([]byte, len(big))
		if _, err := io.ReadFull(d[1], buf); err != nil || string(buf) != string(big) {
			t.Fatalf("ws data: %v", err)
		}
	}
}
