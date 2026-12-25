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

// Link describes one point-to-point link and the servers it joins.
type Link struct {
	Mode, Name  string
	Src, Dst    netip.Addr // the servers
	Local, Peer netip.Addr // the ends of the link
	MTU, Port   int
	Key         uint32 // GRE key, VNI, session or tunnel ID
	// Secret is shared by both ends of an ipsec link; Client starts its key
	// exchange.
	Secret []byte
	Client bool
}

// kernelMode describes one tunnel driver. The panel, the fleet planner
// and the kernel code all read this table.
type kernelMode struct {
	outer4, outer6 bool // underlay families
	inner4, inner6 bool // link address families
	port           bool // carried in UDP on a port of its own
	raw            bool // served by this process through a raw socket
	secret         bool
	minKey, maxKey uint32
	// slot names what the kernel tells such devices apart by: two modes of
	// one slot cannot join the same pair of servers.
	slot string
}

var kernelModes = map[string]kernelMode{
	"gre":       {outer4: true, inner4: true, inner6: true, slot: "gre"},
	"xgre":      {outer4: true, inner4: true, inner6: true, minKey: 1, maxKey: 1<<32 - 1},
	"gre-ecmp":  {outer4: true, inner4: true, inner6: true, minKey: 1, maxKey: 1<<laneShift - 1},
	"xgre-ipip": {outer4: true, inner4: true, minKey: 1, maxKey: 1<<32 - 1},
	"fou-gre":   {outer4: true, inner4: true, inner6: true, port: true, maxKey: 1<<24 - 1, slot: "gre"},
	"ip6gre":    {outer6: true, inner4: true, inner6: true},
	"ipip":      {outer4: true, inner4: true, slot: "ipip"},
	"fou-ipip":  {outer4: true, inner4: true, port: true, slot: "ipip"},
	"gue-ipip":  {outer4: true, inner4: true, port: true, slot: "ipip"},
	"sit":       {outer4: true, inner6: true, slot: "sit"},
	"6to4":      {outer4: true, inner6: true, slot: "sit any"},
	"6to4-gre":  {outer4: true, inner4: true, inner6: true, slot: "sit"},
	"6to4-ipip": {outer4: true, inner4: true, slot: "sit"},
	"isatap":    {outer4: true, inner6: true, slot: "sit any"},
	"ip4ip6":    {outer6: true, inner4: true, slot: "ip6tnl"},
	"ip6ip6":    {outer6: true, inner6: true, slot: "ip6tnl"},
	"gretap":    {outer4: true, inner4: true, inner6: true, maxKey: 1<<32 - 1},
	"ip6gretap": {outer6: true, inner4: true, inner6: true, maxKey: 1<<32 - 1},
	"erspan":    {outer4: true, inner4: true, inner6: true, minKey: 1, maxKey: 1<<10 - 1},
	"ip6erspan": {outer6: true, inner4: true, inner6: true, minKey: 1, maxKey: 1<<10 - 1},
	"vxlan":     {outer4: true, outer6: true, inner4: true, inner6: true, port: true, minKey: 1, maxKey: 1<<24 - 1},
	"geneve":    {outer4: true, outer6: true, inner4: true, inner6: true, port: true, minKey: 1, maxKey: 1<<24 - 1},
	"l2tpv3":    {outer4: true, outer6: true, inner4: true, inner6: true, port: true, minKey: 1, maxKey: 1<<32 - 1},
	"bareudp":   {outer4: true, outer6: true, inner4: true, inner6: true, port: true},
	"eoip":      {outer4: true, inner4: true, inner6: true, raw: true, minKey: 1, maxKey: 1<<16 - 1},
	"etherip":   {outer4: true, outer6: true, inner4: true, inner6: true, raw: true, slot: "etherip"},
	"ipsec":     {outer4: true, outer6: true, inner4: true, inner6: true, port: true, secret: true, minKey: 1, maxKey: 1<<32 - 1},
	"ipsec-udp": {outer4: true, outer6: true, inner4: true, inner6: true, port: true, secret: true, minKey: 1, maxKey: 1<<32 - 1},
}

// A gre-ecmp link has several GRE devices. The top bits of the key number them.
const (
	greLanes  = 4
	laneShift = 28
)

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

// KernelRaw reports a mode this process serves itself through a raw socket,
// KernelSecret one whose ends share a secret.
func KernelRaw(mode string) bool { return kernelModes[mode].raw }

// KernelSecret is described at KernelRaw.
func KernelSecret(mode string) bool { return kernelModes[mode].secret }

// KernelID turns a link number into an identifier the mode accepts.
func KernelID(mode string, n int) uint32 {
	return uint32(uint64(n)%uint64(kernelModes[mode].maxKey)) + 1
}

// KernelClash reports two modes that cannot join the same pair of servers,
// because the kernel would not tell their packets apart.
func KernelClash(a, b string) bool {
	s := kernelModes[a].slot
	return a != b && s != "" && s == kernelModes[b].slot
}

// SixToFour is the address of a server in the 6to4 network.
func SixToFour(underlay netip.Addr) netip.Addr {
	v4 := underlay.As4()
	b := [16]byte{0x20, 0x02, 15: 1}
	copy(b[2:], v4[:])
	return netip.AddrFrom16(b)
}

// lowerPair gives the hidden lower link of a stacked mode its addresses.
// Both ends compute the same two from the key.
func lowerPair(key uint32, src, dst netip.Addr) (local, peer netip.Addr) {
	n := uint16(16<<8 + key%(112<<7)*2) // 169.254.16.0 to 169.254.127.255
	a := netip.AddrFrom4([4]byte{169, 254, byte(n >> 8), byte(n)})
	if src.Less(dst) {
		return a, a.Next()
	}
	return a.Next(), a
}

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

// Validate checks the same family, key and port rules on the panel and Linux.
// The secret is not needed to describe a link, so it is checked when it starts.
func (l Link) Validate() error {
	k, ok := kernelModes[l.Mode]
	if !ok {
		return errors.New("unsupported kernel link or address family")
	}
	if l.Mode == "6to4" {
		if !validName.MatchString(l.Name) || !l.Src.Is4() || !l.Dst.Is4() || l.Src == l.Dst || !l.Src.IsGlobalUnicast() || !l.Dst.IsGlobalUnicast() ||
			l.Local != SixToFour(l.Src) || l.Peer != SixToFour(l.Dst) || l.MTU < 1280 || l.MTU > 9000 {
			return errors.New("6to4 needs two IPv4 servers and their own 2002: addresses, which end in ::1")
		}
	} else if err := validateEndpoints(l.Name, l.Src, l.Dst, l.Local, l.Peer, l.MTU); err != nil {
		return err
	}
	if l.Src.Is4() && !k.outer4 || l.Src.Is6() && !k.outer6 || l.Local.Is4() && !k.inner4 || l.Local.Is6() && !k.inner6 {
		return errors.New("unsupported kernel link or address family")
	}
	if l.Key < k.minKey || l.Key > k.maxKey {
		return fmt.Errorf("%s: the link identifier must be %d..%d", l.Mode, k.minKey, k.maxKey)
	}
	if k.port && (l.Port < 1024 || l.Port > 65535) {
		return errors.New("kernel port must be 1024..65535")
	}
	if !k.port && l.Port != 0 {
		return errors.New("unexpected kernel port")
	}
	if l.Mode == "isatap" && (!isatapMatches(l.Local, l.Src) || !isatapMatches(l.Peer, l.Dst)) {
		return errors.New("isatap link addresses must end in 0:5efe: and the underlay IPv4 address")
	}
	return nil
}
