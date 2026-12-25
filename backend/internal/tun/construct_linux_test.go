package tun

import (
	"net/netip"
	"testing"
)

// addrsFor returns valid underlay and link addresses for a mode, so the
// pure construction code can be exercised without creating any device.
func addrsFor(mode string) (src, dst, local, peer netip.Addr) {
	k := kernelModes[mode]
	v4a, v4b := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
	v6a, v6b := netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("2001:db8::2")
	in4a, in4b := netip.MustParseAddr("10.9.0.1"), netip.MustParseAddr("10.9.0.2")
	in6a, in6b := netip.MustParseAddr("fd44::1"), netip.MustParseAddr("fd44::2")
	src, dst = v4a, v4b
	if k.outer6 && !k.outer4 {
		src, dst = v6a, v6b
	}
	local, peer = in4a, in4b
	if k.inner6 && !k.inner4 {
		local, peer = in6a, in6b
	}
	switch mode {
	case "6to4", "6to4-gre", "6to4-ipip":
		if mode == "6to4" {
			local, peer = SixToFour(src), SixToFour(dst)
		}
	case "isatap":
		local, peer = ISATAPAddr(1, src), ISATAPAddr(1, dst)
	}
	return src, dst, local, peer
}

// TestConstructEveryMode validates and builds the device structs of every
// kernel mode without touching the kernel, covering the construction paths
// that the privileged pair test also runs.
func TestConstructEveryMode(t *testing.T) {
	for mode, k := range kernelModes {
		src, dst, local, peer := addrsFor(mode)
		l := Link{Mode: mode, Name: "mtk", Src: src, Dst: dst, Local: local, Peer: peer, MTU: 1380, Key: k.minKey, Port: 0}
		if k.port {
			l.Port = 41005
		}
		if err := l.Validate(); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		if KernelOverhead(mode) < 0 || (!KernelUnderlay(mode, false) && !KernelUnderlay(mode, true)) {
			t.Fatalf("%s: no overhead or underlay", mode)
		}
		if k.raw || k.secret || mode == "gre-ecmp" { // these use their own build paths
			continue
		}
		for _, layer := range l.layers() {
			base, _, err := encapPlan(layer.Mode, layer.Port)
			if err != nil {
				t.Fatalf("%s encap %s: %v", mode, layer.Mode, err)
			}
			layer.Mode = base
			link, err := kernelDevice(layer)
			if err != nil {
				t.Fatalf("%s layer %s: %v", mode, layer.Mode, err)
			}
			if link.Attrs().Name == "" {
				t.Fatalf("%s: unnamed device", mode)
			}
		}
	}
}

func TestIPEncap(t *testing.T) {
	e := &ipEncap{src: netip.MustParseAddr("192.0.2.1"), dst: netip.MustParseAddr("192.0.2.2")}
	if e.Type() == 0 {
		t.Fatal("no encap type")
	}
	b, err := e.Encode()
	if err != nil || len(b) == 0 {
		t.Fatal("encode", err)
	}
	if !e.Equal(&ipEncap{src: e.src, dst: e.dst}) || e.Equal(&ipEncap{src: e.dst, dst: e.src}) {
		t.Fatal("equality")
	}
	if e.String() == "" || e.Decode(nil) == nil {
		t.Fatal("string or decode")
	}
	v6 := &ipEncap{src: netip.MustParseAddr("2001:db8::1"), dst: netip.MustParseAddr("2001:db8::2")}
	if v6.Type() == e.Type() {
		t.Fatal("families share an encap type")
	}
}
