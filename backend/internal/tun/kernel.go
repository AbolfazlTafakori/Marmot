package tun

import (
	"errors"
	"fmt"
	"net/netip"
)

func validateEndpoints(name string, src, dst, local, peer netip.Addr, mtu int) error {
	if err := Validate(name, local, peer, mtu); err != nil {
		return err
	}
	if !src.IsGlobalUnicast() || !dst.IsGlobalUnicast() || src.Is4In6() || dst.Is4In6() || src.Zone() != "" || dst.Zone() != "" || src.BitLen() != dst.BitLen() || src == dst || src == local || src == peer || dst == local || dst == peer {
		return errors.New("need distinct unicast underlay endpoints, separate from link addresses")
	}

	return nil
}

// kernelMode describes one Linux tunnel driver. The panel, the fleet planner
// and the kernel code all read this table.
type kernelMode struct {
	outer4, outer6 bool // underlay families
	inner4, inner6 bool // link address families
	port           bool // carried in UDP on a port of its own
	minKey, maxKey uint32
}

var kernelModes = map[string]kernelMode{
	"gre":       {outer4: true, inner4: true, inner6: true},
	"xgre":      {outer4: true, inner4: true, inner6: true, minKey: 1, maxKey: 1<<32 - 1},
	"fou-gre":   {outer4: true, inner4: true, inner6: true, port: true, maxKey: 1<<24 - 1},
	"ip6gre":    {outer6: true, inner4: true, inner6: true},
	"ipip":      {outer4: true, inner4: true},
	"gue-ipip":  {outer4: true, inner4: true, port: true},
	"sit":       {outer4: true, inner6: true},
	"isatap":    {outer4: true, inner6: true},
	"ip4ip6":    {outer6: true, inner4: true},
	"ip6ip6":    {outer6: true, inner6: true},
	"gretap":    {outer4: true, inner4: true, inner6: true, maxKey: 1<<32 - 1},
	"ip6gretap": {outer6: true, inner4: true, inner6: true, maxKey: 1<<32 - 1},
	"erspan":    {outer4: true, inner4: true, inner6: true, minKey: 1, maxKey: 1<<10 - 1},
	"vxlan":     {outer4: true, outer6: true, inner4: true, inner6: true, port: true, minKey: 1, maxKey: 1<<24 - 1},
	"geneve":    {outer4: true, outer6: true, inner4: true, inner6: true, port: true, minKey: 1, maxKey: 1<<24 - 1},
	"l2tpv3":    {outer4: true, outer6: true, inner4: true, inner6: true, port: true, minKey: 1, maxKey: 1<<32 - 1},
}

// KernelUnderlay reports whether mode runs over IPv4 or, with v6, IPv6.
func KernelUnderlay(mode string, v6 bool) bool {
	k := kernelModes[mode]
	return v6 && k.outer6 || !v6 && k.outer4
}

// KernelNeedsIPv6Link reports a mode that carries only IPv6.
func KernelNeedsIPv6Link(mode string) bool { k := kernelModes[mode]; return k.inner6 && !k.inner4 }

// KernelPort reports a mode that needs a UDP port, KernelKey one that needs
// an identifier (GRE key, VNI, session).
func KernelPort(mode string) bool { return kernelModes[mode].port }

// KernelKey is described at KernelPort.
func KernelKey(mode string) bool { return kernelModes[mode].minKey > 0 }

// ISATAPAddr is the link address an ISATAP node must use: the driver finds
// the underlay address of a peer in its last four bytes.
func ISATAPAddr(prefix uint16, underlay netip.Addr) netip.Addr {
	v4 := underlay.As4()
	b := [16]byte{0xfd, 0x73, byte(prefix >> 8), byte(prefix), 10: 0x5e, 11: 0xfe}
	copy(b[12:], v4[:])
	return netip.AddrFrom16(b)
}

func isatapMatches(inner, outer netip.Addr) bool {
	b, v4 := inner.As16(), outer.As4()
	return b[8]&^2 == 0 && b[9] == 0 && b[10] == 0x5e && b[11] == 0xfe && [4]byte(b[12:]) == v4
}

// ValidateKernel checks the same family, key and port rules on the panel and Linux.
func ValidateKernel(mode, name string, src, dst, local, peer netip.Addr, mtu, port int, key uint32) error {
	if err := validateEndpoints(name, src, dst, local, peer, mtu); err != nil {
		return err
	}
	k, ok := kernelModes[mode]
	if !ok || src.Is4() && !k.outer4 || src.Is6() && !k.outer6 || local.Is4() && !k.inner4 || local.Is6() && !k.inner6 {
		return errors.New("unsupported kernel link or address family")
	}
	if key < k.minKey || key > k.maxKey {
		return fmt.Errorf("%s: the link identifier must be %d..%d", mode, k.minKey, k.maxKey)
	}
	if k.port && (port < 1024 || port > 65535) {
		return errors.New("kernel port must be 1024..65535")
	}
	if !k.port && port != 0 {
		return errors.New("unexpected kernel port")
	}
	if mode == "isatap" && (!isatapMatches(local, src) || !isatapMatches(peer, dst)) {
		return errors.New("isatap link addresses must end in 0:5efe: and the underlay IPv4 address")
	}
	return nil
}
