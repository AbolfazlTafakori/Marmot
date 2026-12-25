package rawip

import (
	"bytes"
	"testing"
)

func TestClientHelloCarriesSNI(t *testing.T) {
	hello, err := clientHello("www.cloudflare.com")
	if err != nil {
		t.Fatal(err)
	}
	if hello[0] != tlsHandshake || hello[5] != 1 { // record type, handshake type ClientHello
		t.Fatal("not a ClientHello record")
	}
	if !bytes.Contains(hello, []byte("www.cloudflare.com")) {
		t.Fatal("the name is absent")
	}
	for _, bad := range []string{"", "a b", "x/y", string(make([]byte, 300))} {
		if _, err := clientHello(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestStripHello(t *testing.T) {
	hello, _ := clientHello("example.org")
	stream := append(append([]byte{}, hello...), []byte("payload")...)
	rest, done, bad := stripHello(stream)
	if !done || bad || string(rest) != "payload" {
		t.Fatalf("done=%v bad=%v rest=%q", done, bad, rest)
	}
	if _, done, _ := stripHello(hello[:8]); done {
		t.Fatal("a partial record was accepted")
	}
	if _, _, bad := stripHello([]byte{0x17, 0, 0, 0, 1, 0}); !bad {
		t.Fatal("a non-handshake record passed")
	}
}
