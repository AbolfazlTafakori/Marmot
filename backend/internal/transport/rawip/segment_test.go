package rawip

import (
	"bytes"
	"net/netip"
	"testing"
)

func TestSegmentRoundTrip(t *testing.T) {
	a, b := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
	for _, flags := range []byte{flagSYN, flagSYN | flagACK, flagPSH | flagACK} {
		in := segment{src: 1000, dst: 443, seq: 0xFFFFFFF0, ack: 7, flags: flags, tsVal: 99, payload: []byte("odd")}
		raw := appendSegment([]byte("prefix"), in, 55, a, b)[len("prefix"):]
		if sum := checksum(raw, pseudoHeader(a, b, 6, len(raw))); sum != 0 {
			t.Fatalf("checksum leaves %#x", sum)
		}
		out, ok := parseSegment(raw)
		if !ok || out.src != in.src || out.dst != in.dst || out.seq != in.seq || out.ack != in.ack ||
			out.flags != flags || out.tsVal != in.tsVal || !bytes.Equal(out.payload, in.payload) {
			t.Fatalf("%+v", out)
		}
	}
}

func FuzzParseSegment(f *testing.F) {
	a := netip.MustParseAddr("192.0.2.1")
	f.Add(appendSegment(nil, segment{flags: flagSYN}, 0, a, a))
	f.Fuzz(func(_ *testing.T, b []byte) { _, _ = parseSegment(b) })
}
