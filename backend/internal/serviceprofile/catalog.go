package serviceprofile

import (
	"regexp"
	"strings"
)

// Family identifies the owner of the device or local forwarding socket.
type Family string

// Registered managed profile families.
const (
	Carrier  Family = "carrier"
	Tunnel   Family = "tun"
	Kernel   Family = "kernel"
	Datagram Family = "shabdiz"
	AWG      Family = "awg"
	OpenVPN  Family = "openvpn"
	Naive    Family = "naive"
)

// The profile validator, managed transport and engine launcher share this
// catalog. Protocol-specific validation remains in the owning package.
var families = []struct {
	family Family
	modes  []string
}{
	{Carrier, []string{"xhttp", "vision", "reality"}},
	{Tunnel, []string{"tun", "direct-tls", "direct-ws", "direct-masque"}},
	{Kernel, []string{
		"gre", "ip6gre", "xgre", "gre-ecmp", "xgre-ipip", "fou-gre", "fou-ipip", "gue-ipip", "bareudp",
		"ipip", "sit", "6to4", "6to4-gre", "6to4-ipip", "isatap", "ip4ip6", "ip6ip6",
		"gretap", "ip6gretap", "erspan", "ip6erspan", "vxlan", "geneve", "l2tpv3", "eoip", "etherip",
		"ipsec", "ipsec-udp",
	}},
	{Datagram, []string{"shabdiz-udp", "shabdiz-tcp"}},
	{AWG, []string{"awg", "wireguard"}},
	{OpenVPN, []string{"openvpn-udp", "openvpn-tcp"}},
	{Naive, []string{"naive-server", "naive-client"}},
}

// Name limits systemd instances to fixed families and safe file names.
var Name = func() *regexp.Regexp {
	names := make([]string, 0, len(families))
	for _, f := range families {
		names = append(names, regexp.QuoteMeta(string(f.family)))
	}
	return regexp.MustCompile("^marmot-(" + strings.Join(names, "|") + ")@[A-Za-z0-9][A-Za-z0-9_-]{0,47}$")
}()

// Owner returns the family of a validated unit name, or the empty family.
func Owner(name string) Family {
	if !Name.MatchString(name) {
		return ""
	}
	prefix, _, _ := strings.Cut(name, "@")
	return Family(strings.TrimPrefix(prefix, "marmot-"))
}

// Protocol resolves a mode only in its declared family.
func Protocol(name, mode string) Family {
	owner := Owner(name)
	for _, f := range families {
		if f.family != owner {
			continue
		}
		for _, m := range f.modes {
			if m == mode {
				return owner
			}
		}
	}
	return ""
}

// FamilyFor returns the registered owner of a protocol mode.
func FamilyFor(mode string) Family {
	for _, f := range families {
		for _, m := range f.modes {
			if m == mode {
				return f.family
			}
		}
	}
	return ""
}

// KernelModes lists the kernel links.
func KernelModes() []string {
	for _, f := range families {
		if f.family == Kernel {
			return f.modes
		}
	}
	return nil
}

// Modes lists supported profile modes in registration order.
func Modes() []string {
	var names []string
	for _, f := range families {
		names = append(names, f.modes...)
	}
	return names
}
