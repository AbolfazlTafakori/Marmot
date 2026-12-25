package carrier

import (
	"bytes"
	"strings"
	"testing"

	"net/netip"
)

func TestEmbeddedSuppressesLogs(t *testing.T) {
	p := Profile{Mode: "vision", Role: "client", ID: "a1b2c3d4-0000-4000-8000-000000000001", ServerName: "example.org",
		Listen: netip.MustParseAddrPort("127.0.0.1:443"), Remote: netip.MustParseAddrPort("192.0.2.1:443")}
	var buf bytes.Buffer
	if err := Embedded(p, &buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, `"loglevel":"none"`) || !strings.Contains(out, "xtls-rprx-vision") {
		t.Fatalf("embedded config missing fields: %s", out)
	}
	// The embedded client pins the destination and encryption.
	if !strings.Contains(out, `"encryption":"none"`) {
		t.Fatal("no encryption field")
	}
}
