package native

import (
	"context"
	"net/netip"
	"strings"
	"time"

	"marmot/internal/serviceprofile"
	"marmot/internal/tun"
)

// ResolveMTU returns p with the MTU of its path in place of 0 (automatic).
// A server that waits for its peer, and one whose peer does not answer
// pings, gets a value that fits common paths.
func ResolveMTU(ctx context.Context, name string, p serviceprofile.Profile) serviceprofile.Profile {
	var overhead int
	var far, source netip.Addr
	switch serviceprofile.Owner(name) {
	case serviceprofile.Kernel:
		overhead = tun.KernelOverhead(p.Mode)
		far, _ = netip.ParseAddr(p.Addr)
		source, _ = netip.ParseAddr(p.Source)
	case serviceprofile.AWG, serviceprofile.OpenVPN:
		overhead = 8 + 32 // UDP and WireGuard
		if serviceprofile.Owner(name) == serviceprofile.OpenVPN {
			overhead = 60 // its TCP mode has the largest headers
		}
		if a, err := netip.ParseAddrPort(p.Addr); err == nil && p.Role == "client" {
			far = a.Addr()
		}
	default:
		return p
	}
	if p.MTU != 0 {
		return p
	}
	p.MTU = tun.DefaultMTU
	if far.IsValid() {
		ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		if path, err := tun.PathMTU(ctx, source, far); err == nil {
			p.MTU = tun.LinkMTU(path, overhead, far.Is6(), strings.Contains(p.Local, ":"))
		}
	}
	return p
}
