package rawip

import "testing"

// TestFrames parses the length-prefixed packets of a stream.
func TestFrames(t *testing.T) {
	stream := []byte{0, 3, 'a', 'b', 'c', 0, 1, 'x'}
	var r frames = stream
	buf := make([]byte, 16)
	if n, ok := r.next(buf); !ok || string(buf[:n]) != "abc" {
		t.Fatalf("first frame %q %v", buf[:n], ok)
	}
	if n, ok := r.next(buf); !ok || string(buf[:n]) != "x" {
		t.Fatalf("second frame %q %v", buf[:n], ok)
	}
	if _, ok := r.next(buf); ok {
		t.Fatal("extra frame")
	}
	// A truncated length prefix and an oversized frame both stop iteration.
	for _, bad := range [][]byte{{0}, {0, 9, 'a'}, {0, 0}} {
		var r frames = bad
		if _, ok := r.next(buf); ok {
			t.Fatalf("accepted %v", bad)
		}
	}
	short := make([]byte, 1)
	var big frames = []byte{0, 5, 'a', 'b', 'c', 'd', 'e'}
	if _, ok := big.next(short); ok {
		t.Fatal("frame larger than the buffer")
	}
}

// TestFlowAck advances the numbers a flow acknowledges, without any socket.
func TestFlowAck(t *testing.T) {
	f := &flow{}
	f.received(&segment{seq: 100, flags: flagSYN})
	if f.ack != 101 {
		t.Fatalf("SYN takes one number, ack=%d", f.ack)
	}
	f.received(&segment{seq: 101, flags: flagPSH | flagACK, payload: []byte("hello"), tsVal: 42})
	if f.ack != 106 || f.tsRecent != 42 {
		t.Fatalf("ack=%d ts=%d", f.ack, f.tsRecent)
	}
	// An old segment does not move the acknowledgement backward.
	f.received(&segment{seq: 50, flags: flagACK, payload: []byte("old")})
	if f.ack != 106 {
		t.Fatalf("reordered segment moved ack to %d", f.ack)
	}
}
