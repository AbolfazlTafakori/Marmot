package quic

import (
	"bytes"
	"net"
	"testing"
	"time"
)

func TestObfsRoundTrip(t *testing.T) {
	a, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	oa, ob := newObfsConn(a, "k"), newObfsConn(b, "k")
	msg := bytes.Repeat([]byte{0, 1, 2, 0xff, 0x80}, 240) // 1200 bytes, like a QUIC Initial
	if _, err := oa.WriteTo(msg, b.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	_ = ob.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 1500)
	n, from, err := ob.ReadFrom(buf)
	if err != nil || !bytes.Equal(buf[:n], msg) {
		t.Fatalf("n=%d from=%v err=%v equal=%v", n, from, err, bytes.Equal(buf[:n], msg))
	}
	// A different secret does not recover the datagram.
	oc := newObfsConn(b, "other")
	if _, err := oa.WriteTo(msg, b.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	_ = oc.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err = oc.ReadFrom(buf)
	if err == nil && bytes.Equal(buf[:n], msg) {
		t.Fatal("wrong secret decoded the datagram")
	}
}
