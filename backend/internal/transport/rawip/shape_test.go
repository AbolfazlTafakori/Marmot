package rawip

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"net/netip"
	"testing"
)

func TestShapesRoundTrip(t *testing.T) {
	for name, s := range shapes {
		up, down := shapeTags(name, 443)
		if up == down || up < 256 || down < 256 {
			t.Errorf("%s: tags %d %d", name, up, down)
		}
		for n := 1; n < 1400; n += 97 {
			for _, toServer := range []bool{true, false} {
				body := bytes.Repeat([]byte{0xA5}, n)
				h := header{seq: 0x01020304, toServer: toServer, src: netip.MustParseAddr("192.0.2.1"), dst: netip.MustParseAddr("2001:db8::2")}
				raw := s.appendShaped([]byte("prefix"), up, 77, h, body)[len("prefix"):]
				if got := binary.BigEndian.Uint16(raw[s.tagAt:]); got != up {
					t.Fatalf("%s: tag %d, want %d", name, got, up)
				}
				if id, got := s.open(raw); id != 77 || !bytes.Equal(got, body) {
					t.Fatalf("%s: flow %d, %d bytes of %d", name, id, len(got), n)
				}
				check(t, name, raw)
			}
		}
	}
}

// check verifies what a firewall that understands the protocol would.
func check(t *testing.T, name string, b []byte) {
	t.Helper()
	ok := true
	switch name {
	case ICMP:
		ok = checksum(b, 0) == 0
	case "raw-ipip":
		ok = checksum(b[:20], 0) == 0 && int(binary.BigEndian.Uint16(b[2:])) == len(b)
	case "raw-6in4":
		ok = checksum(b[8:], uint32(17+len(b)-40)) == 0
	case "raw-sctp":
		c := bytes.Clone(b)
		clear(c[8:12])
		ok = len(b)%4 == 0 && binary.LittleEndian.Uint32(b[8:]) == crc32.Checksum(c, castagnoli)
	case "raw-dccp":
		ps := pseudoSum(netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("2001:db8::2"), 33, len(b))
		ok = b[8] == 2<<1|1 && checksum(b[:16], ps) == 0
	case "raw-udplite":
		ps := pseudoSum(netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("2001:db8::2"), 136, len(b))
		ok = binary.BigEndian.Uint16(b[4:]) == 8 && checksum(b[:8], ps) == 0
	case "raw-mpls":
		ok = b[2]&1 == 0 && b[6]&1 == 1 && b[3] == 64 && b[7] == 64
	}
	if !ok {
		t.Fatalf("%s: malformed packet %x", name, b[:min(len(b), 64)])
	}
}

func FuzzOpenShape(f *testing.F) {
	f.Add([]byte("0123456789abcdef0123456789abcdef"))
	f.Fuzz(func(_ *testing.T, b []byte) {
		for _, s := range shapes {
			_, _ = s.open(b)
		}
	})
}
