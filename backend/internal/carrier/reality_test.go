package carrier

import (
	"bytes"
	"encoding/json"
	"net/netip"
	"testing"
)

func TestRealityConfig(t *testing.T) {
	const id = "a1b2c3d4-0000-4000-8000-000000000001"
	server := Profile{Mode: "reality", Role: "server", ID: id, ServerName: "www.microsoft.com", ShortID: "01ab",
		PrivateKey: "aGVsbG8", Listen: netip.MustParseAddrPort("0.0.0.0:443"), Local: netip.MustParseAddrPort("127.0.0.1:9000")}
	client := Profile{Mode: "reality", Role: "client", ID: id, ServerName: "www.microsoft.com", ShortID: "01ab",
		PublicKey: "d29ybGQ", Listen: netip.MustParseAddrPort("127.0.0.1:443"), Remote: netip.MustParseAddrPort("192.0.2.1:443")}
	for _, tc := range []struct {
		p    Profile
		want []string
	}{
		{server, []string{`"security":"reality"`, `"dest":"www.microsoft.com:443"`, `"privateKey":"aGVsbG8"`, `"shortIds":["01ab"]`, `"flow":"xtls-rprx-vision"`}},
		{client, []string{`"security":"reality"`, `"publicKey":"d29ybGQ"`, `"shortId":"01ab"`, `"fingerprint":"chrome"`, `"spiderX":"/"`}},
	} {
		var buf bytes.Buffer
		if err := Encode([]Profile{tc.p}, &buf); err != nil {
			t.Fatalf("%s: %v", tc.p.Role, err)
		}
		// Re-marshal canonically so field order does not matter.
		var parsed map[string]any
		if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(parsed)
		flat := string(got)
		for _, w := range tc.want {
			var one map[string]any
			_ = json.Unmarshal([]byte("{"+w+"}"), &one)
			for k, v := range one {
				vb, _ := json.Marshal(v)
				if !bytes.Contains(got, []byte(`"`+k+`":`+string(vb))) {
					t.Errorf("%s: missing %s in %s", tc.p.Role, w, flat)
				}
			}
		}
		if bytes.Contains(got, []byte("tlsSettings")) || bytes.Contains(got, []byte(`"security":"tls"`)) {
			t.Errorf("%s: TLS settings leaked into reality", tc.p.Role)
		}
	}
	// A bad short ID is refused.
	bad := server
	bad.ShortID = "xyz"
	if _, _, err := bad.Compile("t"); err == nil {
		t.Fatal("accepted a non-hex short ID")
	}
}
