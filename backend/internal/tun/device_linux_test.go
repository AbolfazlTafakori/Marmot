package tun

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"marmot/internal/frame"
)

func TestLinuxTUN(t *testing.T) {
	if os.Getenv("MARMOT_TEST_TUN") != "1" {
		t.Skip("requires isolated Linux networking")
	}
	dev, err := Open("marmot0", a, b, 1400)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	if dup, err := Open("marmot0", a, b, 1400); err == nil {
		_ = dup.Close()
		t.Fatal("duplicate device")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	conn, peer := net.Pipe()
	defer peer.Close()
	done := make(chan error, 1)
	go func() { done <- Bridge(ctx, dev, conn, a, b, 1400) }()
	socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: a.AsSlice()})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	deadline := time.Now().Add(3 * time.Second)
	_ = socket.SetDeadline(deadline)
	_ = peer.SetDeadline(deadline)
	dest := &net.UDPAddr{IP: b.AsSlice(), Port: socket.LocalAddr().(*net.UDPAddr).Port}
	if _, err = socket.WriteToUDP([]byte("marmot"), dest); err != nil {
		t.Fatal(err)
	}
	packet := make([]byte, 1400)
	n, err := frame.ReadDatagram(peer, packet)
	if err != nil || n != 34 || !valid(packet[:n], a, b) {
		select {
		case reason := <-done:
			t.Fatal(n, err, reason)
		case <-time.After(time.Second):
			t.Fatal(n, err)
		}
	}
	copy(packet[12:], b.AsSlice())
	copy(packet[16:], a.AsSlice())
	if err = frame.WriteDatagram(peer, make([]byte, 1402), packet[:n]); err != nil {
		t.Fatal(err)
	}
	n, src, err := socket.ReadFromUDP(packet)
	if err != nil || string(packet[:n]) != "marmot" || !src.IP.Equal(dest.IP) {
		t.Fatal(n, src, err)
	}
	cancel()
	select {
	case err = <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("blocked TUN read")
	}
	if _, err = net.InterfaceByName("marmot0"); err == nil {
		t.Fatal("device not released")
	}
}
