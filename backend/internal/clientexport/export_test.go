package clientexport

import (
	"net/url"
	"strings"
	"testing"

	"marmot/internal/serviceprofile"
)

func TestWireGuardPlain(t *testing.T) {
	c := WireGuardConfig(WGInput{
		PrivateKey: "aPriv", PeerPublicKey: "aPub", Address: "10.0.0.2",
		Endpoint: "198.51.100.7:51820", MTU: 1380,
	})
	for _, want := range []string{
		"[Interface]", "PrivateKey = aPriv", "Address = 10.0.0.2", "MTU = 1380",
		"[Peer]", "PublicKey = aPub", "AllowedIPs = 0.0.0.0/0, ::/0",
		"Endpoint = 198.51.100.7:51820", "PersistentKeepalive = 25",
	} {
		if !strings.Contains(c, want) {
			t.Errorf("config missing %q in:\n%s", want, c)
		}
	}
	if strings.Contains(c, "Jc =") {
		t.Error("plain WireGuard must carry no AmneziaWG knobs")
	}
}

func TestWireGuardAmnezia(t *testing.T) {
	awg := serviceprofile.DeriveAWG("corn-flower")
	c := WireGuardConfig(WGInput{PrivateKey: "p", PeerPublicKey: "q", Address: "10.0.0.3", Endpoint: "h:1", PresharedKey: "psk", AWG: &awg})
	for _, want := range []string{"Jc = ", "Jmin = 40", "S1 = ", "S2 = ", "H1 = ", "H4 = ", "PresharedKey = psk"} {
		if !strings.Contains(c, want) {
			t.Errorf("AWG config missing %q", want)
		}
	}
}

func TestVLESSReality(t *testing.T) {
	link := VLESSLink(VLESSInput{Mode: "reality", UUID: "11111111-1111-1111-1111-111111111111", Host: "203.0.113.9", Port: 443, SNI: "www.example.com", PublicKey: "PBK", ShortID: "abcd", Label: "edge"})
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "vless" || u.User.Username() != "11111111-1111-1111-1111-111111111111" || u.Host != "203.0.113.9:443" || u.Fragment != "edge" {
		t.Fatalf("bad link %q (%v)", link, err)
	}
	q := u.Query()
	for k, v := range map[string]string{"security": "reality", "type": "tcp", "flow": "xtls-rprx-vision", "pbk": "PBK", "sid": "abcd", "sni": "www.example.com", "fp": "chrome"} {
		if q.Get(k) != v {
			t.Errorf("param %s = %q, want %q", k, q.Get(k), v)
		}
	}
}

func TestVLESSVisionAndXHTTP(t *testing.T) {
	v := VLESSLink(VLESSInput{Mode: "vision", UUID: "u", Host: "h", Port: 443, SNI: "s"})
	if q := mustQuery(t, v); q.Get("security") != "tls" || q.Get("flow") != "xtls-rprx-vision" || q.Get("pbk") != "" {
		t.Errorf("vision params wrong: %s", v)
	}
	x := VLESSLink(VLESSInput{Mode: "xhttp", UUID: "u", Host: "h", Port: 8443, SNI: "s", Path: "/pull"})
	if q := mustQuery(t, x); q.Get("type") != "xhttp" || q.Get("path") != "/pull" || q.Get("alpn") != "h2" {
		t.Errorf("xhttp params wrong: %s", x)
	}
	if VLESSLink(VLESSInput{Mode: "nope"}) != "" {
		t.Error("unknown mode must yield no link")
	}
}

func mustQuery(t *testing.T, link string) url.Values {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil {
		t.Fatalf("parse %q: %v", link, err)
	}
	return u.Query()
}

func TestSubscription(t *testing.T) {
	if Subscription([]string{"vless://a", "vless://b"}) != "vless://a\nvless://b" {
		t.Error("subscription joins links by newline")
	}
}
