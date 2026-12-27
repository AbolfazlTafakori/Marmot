package generation

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/handoff"
	"marmot/internal/native"
	"marmot/internal/node"
	"marmot/internal/steering"
	"marmot/internal/testports"
	_ "marmot/internal/transport/tcp"
)

const firstToken = "aaaaaaaaaaaaaaaaaaaaaaaa"
const nextToken = "bbbbbbbbbbbbbbbbbbbbbbbb"

func planeConfig(t *testing.T) []byte {
	t.Helper()
	return fmt.Appendf(nil, `schema_version = 2
[node]
id = "entry-01"
identity_key_file = "identity.key"
[[peers]]
id = "exit-01"
public_key = %q
ipv4_pool = ["127.0.0.1"]
 [[peers.endpoints]]
 transport = "tcp"
 ports = [9443]
[[tunnels]]
id = "first"
 [[tunnels.members]]
 peer_id = "exit-01"
 role = "exit"
 [[tunnels.services]]
 id = "web"
 kind = "port"
 bind = "127.0.0.1"
 port = %d
 target_port = 443
 protocols = ["tcp"]
`, config.FormatPublicKey(make(ed25519.PublicKey, 32)), testports.Available(t))
}

func planeWrite(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPlanePreparation(t *testing.T) {
	t.Chdir(t.TempDir())
	raw := planeConfig(t)
	if _, err := config.Parse(raw); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if prepare(dir, raw, nil) == nil {
		t.Fatal("missing identity")
	}
	planeWrite(t, "identity.key", []byte("fixture"))
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	const data = "service"
	if err := tw.WriteHeader(&tar.Header{Name: "profiles/node", Size: int64(len(data)), Mode: 0600}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(tw, data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := prepare(dir, raw, buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"node.toml": string(raw), "identity.key": "fixture", "fleet/profiles/node": data} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Fatal(name, err)
		}
	}
	if prepare(t.TempDir(), raw, buf.Bytes()[:510]) == nil {
		t.Fatal("partial archive")
	}
	if slotOf(raw) != 0 || slotOf([]byte("# fleet-slot=65536")) != -1 {
		t.Fatal("slot range")
	}
	if Command([]string{"supported"}) != nil || Command([]string{"relative", "stage", firstToken}) == nil {
		t.Fatal("control arguments")
	}
}

func TestPlaneService(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	cfg, err := config.Parse(planeConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	id, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	n, err := node.New(cfg.Config, id, node.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = n.Stop() }()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	started, paused := make(chan struct{}, 1), make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, n, func(c context.Context) error {
			started <- struct{}{}
			<-c.Done()
			paused <- struct{}{}
			return nil
		})
	}()
	w := &worker{dir: dir}
	for !w.command('s') {
		select {
		case err := <-done:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if w.command('r') || w.command('z') || !w.command('a') || !w.command('a') {
		t.Fatal("readiness or activation")
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if !w.command('p') || len(paused) != 1 || len(started) != 0 {
		t.Fatal("non-idempotent activation")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestPlaneControl(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	l, err := listen(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	commands := make(chan workerCommand)
	go dispatchWorker(ctx, l, commands, func(_ byte, c net.Conn) { _ = c.Close() })
	go func() {
		for q := range commands {
			_, _ = q.conn.Write([]byte{1})
			_ = q.conn.Close()
		}
	}()
	s := &supervisor{active: &worker{token: firstToken, dir: dir}, other: &worker{token: nextToken, slot: 5, dir: dir}}
	if s.occupied().Uint64() != 33 {
		t.Fatal("lost slots")
	}
	for _, q := range []struct {
		op, token string
		want      bool
	}{
		{"supports-layout", firstToken, true}, {"unknown", firstToken, false}, {"idle", nextToken, false}, {"check", nextToken, true},
		{"pause-members", nextToken, false}, {"pause-members", firstToken, true}, {"resume-members", firstToken, true},
		{"switch", nextToken, true}, {"switch", nextToken, true}, {"discard", nextToken, false}, {"finish", firstToken, false},
		{"recover", firstToken, true}, {"discard", nextToken, true}, {"finish", firstToken, true},
		{"stage", nextToken, false}, {"reshape", firstToken, false}, {"members", "", false},
	} {
		if s.change(request{Action: q.op, Token: q.token}) != q.want {
			t.Fatal(q.op, q.token)
		}
	}
	if s.active.token != firstToken || !s.retired || s.paused {
		t.Fatal("rollback state")
	}
	s.other = nil
	if !s.change(request{Action: "idle", Token: firstToken}) {
		t.Fatal("unable to reserve")
	}
	if _, err = s.Open(ctx, steering.Rule{}, frame.StreamHeader{}); err == nil || s.active.opening.Load() != 0 {
		t.Fatal("unconfigured route")
	}
	c, err := listen(control)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	go func() {
		for {
			conn, e := c.Accept()
			if e != nil {
				return
			}
			var q request
			if json.NewDecoder(conn).Decode(&q) == nil {
				switch {
				case q.Extended:
					_, _ = io.WriteString(conn, "v2:20")
				case q.Action == "slots":
					_, _ = conn.Write([]byte{3})
				case q.Token == firstToken:
					_, _ = conn.Write([]byte{1})
				}
			}
			_ = conn.Close()
		}
	}()
	for _, action := range []string{"inventory", "slots", "supports-layout"} {
		if err = Command([]string{dir, action, firstToken}); err != nil {
			t.Fatal(action, err)
		}
	}
	if Command([]string{dir, "finish", nextToken}) == nil {
		t.Fatal("missing acknowledgement")
	}
	stop, err := serveKernel(ctx, &kernelPool{links: map[string]*sharedLink{}})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if err = os.Mkdir("child", 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(dir, "child"))
	links := Links{Group: &native.Group{}, Shared: "missing"}
	for _, name := range []string{"missing", "unknown"} {
		if _, e := links.Action(ctx, "status", name); e == nil {
			t.Fatal("unknown link")
		}
	}
}

func TestPlaneHandoff(t *testing.T) {
	t.Chdir(t.TempDir())
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"marmot.internal"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	k, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	spec := handoff.Spec{Token: firstToken, Certificate: data, CA: data, Key: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k})}
	s := &supervisor{entry: true}
	if s.restoreRelay() != nil || s.setupRelay(spec, false) == nil {
		t.Fatal("empty targets")
	}
	spec.Targets = []string{"192.0.2.1:2000"}
	if err = s.setupRelay(spec, true); err != nil || !s.paused {
		t.Fatal(err)
	}
	if !s.stopRelay(firstToken) || s.paused {
		t.Fatal("resume")
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	planeWrite(t, relayFile, raw)
	if err = s.restoreRelay(); err != nil || !s.paused {
		t.Fatal(err)
	}
	if !s.change(request{Action: "end-handoff", Token: firstToken}) {
		t.Fatal("end")
	}
	spec.Targets = nil
	spec.Listen = "127.0.0.1:0"
	if s.setupRelay(spec, false) == nil {
		t.Fatal("loopback admitted to fleet")
	}
	server, err := spec.TLS()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	receiver := &relay{listener: tls.NewListener(ln, server)}
	defer receiver.close()
	go receiver.serve(s, &routeTable{})
	spec.Listen = ""
	client, err := spec.TLS()
	if err != nil {
		t.Fatal(err)
	}
	spec.Targets = []string{ln.Addr().String()}
	r := &relay{config: client, spec: spec}
	stream, err := r.open(t.Context(), []byte{'?'})
	if err != nil {
		t.Fatal(err)
	}
	if r.active.Load() != 1 {
		t.Fatal("missing stream")
	}
	_ = stream.Close()
	_ = stream.Close()
	if r.active.Load() != 0 {
		t.Fatal("double close")
	}
	if _, err = r.open(t.Context(), []byte{'!'}); !errors.Is(err, errUnavailable) {
		t.Fatal("acknowledged malformed probe")
	}
	planeWrite(t, relayFile, []byte("{"))
	if s.restoreRelay() == nil {
		t.Fatal("truncated handoff")
	}
}
