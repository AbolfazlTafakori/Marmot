package tun

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestEtherHeaders(t *testing.T) {
	frame := bytes.Repeat([]byte{0xab}, 60)
	for _, tc := range []struct {
		c    etherCodec
		want string
	}{{etherCodec{eoip: true, id: 0x1234}, "20016400003c3412"}, {etherCodec{}, "3000"}} {
		b := make([]byte, tc.c.size(), 100)
		tc.c.put(b, len(frame))
		if got := hex.EncodeToString(b); got != tc.want {
			t.Fatalf("header %s, want %s", got, tc.want)
		}
		b = append(b, frame...)
		if !bytes.Equal(tc.c.frame(b), frame) {
			t.Fatal("frame lost")
		}
		for n := range tc.c.size() + ethernetSize {
			if tc.c.frame(b[:n]) != nil {
				t.Fatal("accepted a short packet of", n)
			}
		}
		b[0] ^= 1
		if tc.c.frame(b) != nil {
			t.Fatal("accepted another protocol")
		}
	}
	c := etherCodec{eoip: true, id: 1}
	b := make([]byte, 80)
	c.put(b, 60)
	if len(c.frame(b)) != 60 {
		t.Fatal("padding kept")
	}
	if (etherCodec{eoip: true, id: 2}).frame(b) != nil {
		t.Fatal("accepted another tunnel")
	}
	c.put(b, 0)
	if c.frame(b) != nil {
		t.Fatal("a keepalive carries no frame")
	}
}
