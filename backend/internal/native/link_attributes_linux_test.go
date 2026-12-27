package native

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"net/netip"
	"os"
	"testing"

	"marmot/internal/serviceprofile"
	"marmot/internal/tun"
)

// Inspect the request without creating or changing any kernel interface.
func TestNativeLinkAttributes(t *testing.T) {
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	p := serviceprofile.Profile{Device: "test0", Addr: "[2001:db8::1]:51820", Role: "client", Peer: "2001:db8::2", PSK: true}
	build := func(want int) {
		t.Helper()
		a, e := wireGuardConfig(p, dir, tun.Routes{})
		if (e == nil) != (want > 0) || len(a) != want {
			t.Fatal(e, len(a))
		}
	}
	write := func(name string, v byte) {
		t.Helper()
		data := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{v}, 32))
		if e := dir.WriteFile(name, []byte(data+"\r\n"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	build(0)
	write("private.key", 1)
	build(0)
	write("peer.pub", 2)
	build(0)
	write("preshared.key", 0)
	build(0)
	write("preshared.key", 3)
	build(4)
	p.PSK = false
	p.Addr = "192.0.2.1:51820"
	p.Peer = "10.77.0.2"
	p.Role = "server"
	build(5)
	for addr, size := range map[string]int{"[2001:db8::1]:51820": 28, p.Addr: 16} {
		a := netip.MustParseAddrPort(addr)
		b := sockaddr(a)
		if len(b) != size || binary.BigEndian.Uint16(b[2:4]) != a.Port() || !bytes.Contains(b, a.Addr().AsSlice()) {
			t.Fatal(addr)
		}
	}
}
