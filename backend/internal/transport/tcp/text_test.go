package tcp

import (
	"bytes"
	"io"
	"net"
	"testing"
)

// TestTextCodec round-trips odd sizes through the printable-text layer and
// checks the wire carries only text.
func TestTextCodec(t *testing.T) {
	a, b := net.Pipe()
	ta, tb := newTextConn(a), newTextConn(b)
	payloads := [][]byte{[]byte("x"), bytes.Repeat([]byte{0, 1, 2, 255, 254}, 1000), {0}, []byte("hello world")}
	go func() {
		for _, p := range payloads {
			if _, err := ta.Write(p); err != nil {
				t.Error(err)
				return
			}
		}
		_ = a.Close()
	}()
	got, err := io.ReadAll(tb)
	if err != nil {
		t.Fatal(err)
	}
	var want []byte
	for _, p := range payloads {
		want = append(want, p...)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %d bytes, want %d", len(got), len(want))
	}
}

// TestTextWireIsPrintable confirms the bytes on the wire are text.
func TestTextWireIsPrintable(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go func() { _, _ = newTextConn(a).Write(bytes.Repeat([]byte{0xff, 0x00, 0x80}, 64)) }()
	buf := make([]byte, 512)
	n, _ := b.Read(buf)
	for _, c := range buf[:n] {
		if c != '\n' && (c < '-' || c > 'z') {
			t.Fatalf("non-text byte %#x on the wire", c)
		}
	}
}
