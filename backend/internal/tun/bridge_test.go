package tun

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/frame"
)

var a = netip.MustParseAddr("10.218.10.1")
var b = netip.MustParseAddr("10.218.10.2")

func packet(src, dst netip.Addr, n int) []byte {
	data := make([]byte, n)
	data[0] = 0x45
	binary.BigEndian.PutUint16(data[2:], uint16(n))
	copy(data[12:], src.AsSlice())
	copy(data[16:], dst.AsSlice())
	return data
}
func TestTunnelBridge(t *testing.T) {
	for _, bad := range []string{"", "../device", "eth%u", "0123456789abcdef"} {
		if Validate(bad, a, b, 1400) == nil {
			t.Fatal(bad)
		}
	}
	if Validate("test", a, a, 1400) == nil || Validate("test", a, b, 9001) == nil || Validate("test", a, netip.IPv6Loopback(), 1400) == nil {
		t.Fatal("invalid configuration")
	}
	dev, kernel := net.Pipe()
	defer kernel.Close()
	conn, peer := net.Pipe()
	defer peer.Close()
	deadline := time.Now().Add(3 * time.Second)
	_ = kernel.SetDeadline(deadline)
	_ = peer.SetDeadline(deadline)
	done := make(chan error, 1)
	go func() { done <- Bridge(t.Context(), dev, conn, a, b, 1400) }()
	_, _ = kernel.Write(packet(b, a, 32))
	_, _ = kernel.Write(packet(a, b, 1400))
	buf := make([]byte, 1400)
	n, err := frame.ReadDatagram(peer, buf)
	if err != nil || n != 1400 || !valid(buf, a, b) {
		t.Fatal(n, err)
	}
	if err = frame.WriteDatagram(peer, make([]byte, 1402), packet(b, a, 32)); err != nil {
		t.Fatal(err)
	}
	if _, err = io.ReadFull(kernel, buf[:32]); err != nil || !valid(buf[:32], b, a) {
		t.Fatal(err)
	}
	if err = frame.WriteDatagram(peer, make([]byte, 1402), packet(a, b, 32)); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("wrong direction accepted")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("pump leak")
	}
}
func TestTunnelCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	dev, kernel := net.Pipe()
	defer kernel.Close()
	stream, peer := net.Pipe()
	defer peer.Close()
	cancel()
	if err := Bridge(ctx, dev, stream, a, b, 1400); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
