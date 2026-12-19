package native

import (
	"bytes"
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"marmot/internal/serviceprofile"
)

func TestAWGSettings(t *testing.T) {
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	install := func(file, data string) {
		if err := dir.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	key := func(b byte) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)) }
	install("private.key", key(1)+"\n")
	install("peer.pub", key(2)+"\r\n")
	p := serviceprofile.Profile{Role: "client", Mode: "awg", Device: "mt1", Addr: "[2001:db8::1]:1194", Local: "10.77.0.1", Peer: "10.77.0.2", MTU: 1400, Far: "10.8.0.0/16", Keepalive: 17, PSK: true}
	build := func(valid bool) string {
		t.Helper()
		if err := p.Validate("marmot-awg@test"); err != nil {
			t.Fatal(err)
		}
		r, err := p.VPNRoutes()
		if err != nil {
			t.Fatal(err)
		}
		var dst bytes.Buffer
		err = writeConfig(&dst, p, dir, r)
		if (err == nil) != valid {
			t.Fatalf("expected valid=%v: %v", valid, err)
		}
		return dst.String()
	}
	build(false)
	install("preshared.key", key(3))
	cfg := build(true)
	for _, want := range []string{"private_key=" + strings.Repeat("01", 32), "public_key=" + strings.Repeat("02", 32), "preshared_key=" + strings.Repeat("03", 32), "allowed_ip=10.77.0.2/32\nallowed_ip=10.8.0.0/16\nendpoint=[2001:db8::1]:1194\npersistent_keepalive_interval=17\n"} {
		if !strings.Contains(cfg, want) {
			t.Fatal("missing AWG field")
		}
	}
	p.PSK = false
	p.Keepalive = 0
	p.Local, p.Peer, p.Far = "fd11::1", "fd11::2", ""
	if !strings.HasSuffix(build(true), "allowed_ip=fd11::2/128\nendpoint=[2001:db8::1]:1194\npersistent_keepalive_interval=25\n") {
		t.Fatal("IPv6 or default keepalive")
	}
	p.Role, p.Addr = "server", "0.0.0.0:1194"
	cfg = build(true)
	if !strings.Contains(cfg, "listen_port=1194\n") || strings.Contains(cfg, "endpoint=") || strings.Contains(cfg, "preshared_key=") {
		t.Fatal("unexpected server fields")
	}
	for _, bad := range []string{"", key(0), "bad", key(2) + "\n\n", key(2) + "\npublic_key="} {
		install("peer.pub", bad)
		build(false)
	}
}
