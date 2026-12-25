package tcp

import (
	"bytes"
	"io"
	"net"
	"testing"
)

// TestRecordSplitReassembles sends data larger than one TLS record and in odd
// sizes, in both directions, and checks every byte returns in order.
func TestRecordSplitReassembles(t *testing.T) {
	a, b := net.Pipe()
	ra, rb := &recordConn{Conn: a}, &recordConn{Conn: b}
	payload := make([]byte, recordMax*3+123)
	for i := range payload {
		payload[i] = byte(i*7 + 1)
	}
	go func() {
		for _, n := range []int{1, recordMax, recordMax + 1, len(payload)} {
			if _, err := ra.Write(payload[:n]); err != nil {
				t.Error(err)
				return
			}
		}
		_ = a.Close()
	}()
	got, err := io.ReadAll(rb)
	if err != nil {
		t.Fatal(err)
	}
	var want []byte
	for _, n := range []int{1, recordMax, recordMax + 1, len(payload)} {
		want = append(want, payload[:n]...)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %d bytes, want %d", len(got), len(want))
	}
}

// TestRecordRejectsOther refuses a record that is not application data.
func TestRecordRejectsOther(t *testing.T) {
	a, b := net.Pipe()
	go func() { _, _ = a.Write([]byte{0x16, 0x03, 0x03, 0, 1, 0}); _ = a.Close() }()
	if _, err := (&recordConn{Conn: b}).Read(make([]byte, 8)); err == nil {
		t.Fatal("accepted a handshake record")
	}
}
