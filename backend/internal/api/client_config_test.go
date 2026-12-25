package api

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"marmot/internal/serviceprofile"
)

func writeCred(t *testing.T, name, file, body string) {
	t.Helper()
	dir := serviceprofile.Credentials(name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func fleetDir(t *testing.T) {
	t.Helper()
	t.Setenv("MARMOT_FLEET_PROFILES", "1")
	t.Chdir(t.TempDir())
}

func TestBuildWireGuardClient(t *testing.T) {
	fleetDir(t)
	writeCred(t, "marmot-awg@edge", "private.key", "cGx1cw==")
	writeCred(t, "marmot-awg@edge", "peer.pub", "cGVlcg==")
	p := serviceprofile.Profile{Mode: "wireguard", Role: "client", Addr: "198.51.100.7:51820", Local: "10.0.0.2", MTU: 1380}
	v, err := buildClientConfig("marmot-awg@edge", p, "")
	if err != nil {
		t.Fatal(err)
	}
	if v.Kind != "wireguard" || v.Filename != "marmot-awg@edge.conf" {
		t.Fatalf("view %+v", v)
	}
	for _, want := range []string{"PrivateKey = cGx1cw==", "PublicKey = cGVlcg==", "Endpoint = 198.51.100.7:51820", "Address = 10.0.0.2"} {
		if !strings.Contains(v.Content, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestBuildAWGObfuscation(t *testing.T) {
	fleetDir(t)
	writeCred(t, "marmot-awg@a", "private.key", "cA==")
	writeCred(t, "marmot-awg@a", "peer.pub", "cQ==")
	p := serviceprofile.Profile{Mode: "awg", Role: "client", Addr: "h:1", Local: "10.0.0.9", Obfuscation: "secret-word"}
	v, err := buildClientConfig("marmot-awg@a", p, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v.Content, "Jc = ") || !strings.Contains(v.Content, "H1 = ") {
		t.Errorf("awg obfuscation knobs missing:\n%s", v.Content)
	}
}

func TestBuildRealityServer(t *testing.T) {
	fleetDir(t)
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	wantPBK := base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes())
	writeCred(t, "marmot-carrier@x", "reality.key", base64.RawURLEncoding.EncodeToString(priv.Bytes()))
	writeCred(t, "marmot-carrier@x", "reality.sid", "0a1b2c3d")
	p := serviceprofile.Profile{Mode: "reality", Role: "server", Addr: "0.0.0.0:443", ServerName: "www.example.com", ID: "11111111-1111-1111-1111-111111111111"}
	v, err := buildClientConfig("marmot-carrier@x", p, "203.0.113.9")
	if err != nil {
		t.Fatal(err)
	}
	if v.Kind != "vless" {
		t.Fatalf("kind %q", v.Kind)
	}
	for _, want := range []string{"pbk=" + wantPBK, "sid=0a1b2c3d", "203.0.113.9:443", "sni=www.example.com", "security=reality"} {
		if !strings.Contains(v.Content, want) {
			t.Errorf("link missing %q in %s", want, v.Content)
		}
	}
}

func TestBuildRejectsWrongRole(t *testing.T) {
	fleetDir(t)
	if _, err := buildClientConfig("marmot-awg@s", serviceprofile.Profile{Mode: "wireguard", Role: "server", Addr: "h:1"}, ""); err == nil {
		t.Error("a WireGuard server has no client config")
	}
	if _, err := buildClientConfig("marmot-x@y", serviceprofile.Profile{Mode: "tcp", Role: "client", Addr: "h:1"}, ""); err == nil {
		t.Error("a Noise transport has no stock client config")
	}
}
