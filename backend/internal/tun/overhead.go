package tun

// DefaultMTU is used for a link whose path cannot be measured. It leaves
// room for every encapsulation here on a 1500-byte path, and on PPPoE and
// most mobile paths for the lighter ones.
const DefaultMTU = 1380

// kernelOverhead is what each mode adds to a packet, without the outer IP
// header. Modes that carry Ethernet include its 14 bytes.
var kernelOverhead = map[string]int{
	"gre": 8, "xgre": 8, "ip6gre": 16, "fou-gre": 16, "gue-ipip": 12,
	"ipip": 0, "sit": 0, "isatap": 0, "ip4ip6": 8, "ip6ip6": 8,
	"gretap": 22, "ip6gretap": 30, "erspan": 30,
	"vxlan": 30, "geneve": 30, "l2tpv3": 38,
	"6to4": 0, "6to4-gre": 44, "6to4-ipip": 40, "fou-ipip": 8, "bareudp": 8,
	"gre-ecmp": 8, "xgre-ipip": 28, "ip6erspan": 30, "eoip": 22, "etherip": 16,
	// GRE with a key, and ESP with its longest padding.
	"ipsec": 45, "ipsec-udp": 53,
}

// LinkMTU returns the link MTU that fits a path of the given MTU. outer6 and
// inner6 tell the families outside and inside the link.
func LinkMTU(path, overhead int, outer6, inner6 bool) int {
	outer, least := 20, 576
	if outer6 {
		outer = 40
	}
	if inner6 {
		least = 1280
	}
	return min(max(path-outer-overhead, least), 9000)
}

// KernelOverhead is the encapsulation overhead of a kernel mode.
func KernelOverhead(mode string) int { return kernelOverhead[mode] }
