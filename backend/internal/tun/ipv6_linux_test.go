package tun

import (
	"net"
	"net/netip"
	"os"
	"testing"
	"time"
)

func TestLinuxIPv6Routes(t *testing.T) {
	if os.Getenv("MARMOT_TEST_TUN") != "1" {
		t.Skip("requires isolated Linux networking")
	}
	local, peer := netip.MustParseAddr("fd44::1"), netip.MustParseAddr("fd44::2")
	r, err := ParseRoutes(local, peer, "fd55::/64", "fd66::/64")
	if err != nil {
		t.Fatal(err)
	}
	dev, err := OpenRoutes("marmot6", local, peer, 1400, r)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	if dup, err := OpenRoutes("marmot7", local.Next().Next(), peer.Next().Next(), 1400, r); err == nil {
		_ = dup.Close()
		t.Fatal("duplicate route")
	}
	if _, err := net.InterfaceByName("marmot7"); err == nil {
		t.Fatal("partial interface retained")
	}
	s, err := net.ListenUDP("udp6", &net.UDPAddr{IP: local.AsSlice()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	deadline := time.Now().Add(4 * time.Second)
	_ = dev.SetDeadline(deadline)
	_ = s.SetDeadline(deadline)
	dst := netip.MustParseAddr("fd66::42")
	if _, err = s.WriteToUDP([]byte("marmot"), &net.UDPAddr{IP: dst.AsSlice(), Port: s.LocalAddr().(*net.UDPAddr).Port}); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1500)
	for {
		n, err := dev.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		if !packetAllowed(buf[:n], local, peer, r.local, r.remote) {
			continue
		}
		if n != 54 || string(buf[48:n]) != "marmot" {
			t.Fatal(n)
		}
		copy(buf[8:], dst.AsSlice())
		copy(buf[24:], local.AsSlice())
		if _, err = dev.Write(buf[:n]); err != nil {
			t.Fatal(err)
		}
		break
	}
	n, src, err := s.ReadFromUDP(buf)
	if err != nil || string(buf[:n]) != "marmot" || !src.IP.Equal(dst.AsSlice()) {
		t.Fatal(n, src, err)
	}
}
