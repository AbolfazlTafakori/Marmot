package provision

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"marmot/internal/serviceprofile"
	"marmot/internal/tun"
)

// Empty data pools retain legacy SSH addressing and OS source selection.
func (h Host) addresses() []string {
	if len(h.DataIPs) > 0 {
		return h.DataIPs
	}
	return []string{h.IP}
}
func (h Host) allows(mode string) bool { return len(h.Modes) == 0 || slices.Contains(h.Modes, mode) }

func (p Plan) methods() []string {
	modes := []string{p.Mode}
	if p.Mode == "" || p.Mode == "tcp+udp" {
		modes = []string{"tcp", "udp"}
	}
	return append(modes, p.ExtraModes...)
}

func (p Plan) pairLanes(a, b Host) LanePolicy {
	_, l := p.policy()
	if a.Lanes == nil && b.Lanes == nil {
		return l
	}
	if a.Lanes == nil {
		return *b.Lanes
	}
	if b.Lanes == nil {
		return *a.Lanes
	}
	x, y := a.Lanes, b.Lanes
	return LanePolicy{Active: min(x.Active, y.Active), Warm: min(x.Warm, y.Warm), Ready: max(x.Ready, y.Ready), Adaptive: x.Adaptive && y.Adaptive}
}

func (p Plan) validatePaths() error {
	methods := p.methods()
	seen := map[string]bool{}
	known := Modes()
	for _, m := range methods {
		if seen[m] || m == "tcp+udp" || !slices.Contains(known, m) {
			return errors.New("unknown or repeated group transport")
		}
		seen[m] = true
	}
	owners := map[string]string{}
	for _, h := range p.hosts() {
		owners[h.IP] = h.ID
	}
	for _, h := range p.hosts() {
		if h.Lanes != nil && !h.Lanes.Valid() {
			return fmt.Errorf("invalid lane settings for %s", h.ID)
		}
		if len(h.DataIPs) > 16 {
			return errors.New("at most 16 data addresses per host")
		}
		for i, m := range h.Modes {
			if !seen[m] || slices.Contains(h.Modes[:i], m) {
				return fmt.Errorf("invalid transport selection for %s", h.ID)
			}
		}
		for i, s := range h.DataIPs {
			ip, e := netip.ParseAddr(s)
			if e != nil || ip.String() != s || !ip.IsGlobalUnicast() || ip.Is4In6() || ip.Zone() != "" || slices.Contains(h.DataIPs[:i], s) || owners[s] != "" && owners[s] != h.ID {
				return fmt.Errorf("invalid or duplicate data address for %s", h.ID)
			}
			owners[s] = h.ID
		}
	}
	for _, a := range p.Entries {
		for _, b := range p.Exits {
			if !p.pairLanes(a, b).Valid() {
				return fmt.Errorf("incompatible lane settings for %s and %s", a.ID, b.ID)
			}
		}
	}
	return nil
}

func compatible(local, remote string) bool {
	a, e := netip.ParseAddr(local)
	b, f := netip.ParseAddr(remote)
	return e == nil && f == nil && a.Is6() == b.Is6()
}

func remoteIPs(a, b Host) []string {
	if len(a.DataIPs) == 0 {
		return b.addresses()
	}
	var out []string
	for _, ip := range b.addresses() {
		if slices.ContainsFunc(a.DataIPs, func(src string) bool { return compatible(src, ip) }) {
			out = append(out, ip)
		}
	}
	return out
}

func pools(buf *strings.Builder, a, b Host) {
	if len(a.DataIPs) > 0 {
		fmt.Fprintf(buf, "source_ips = [%s]\n", quoted(a.DataIPs))
	}
	var v4, v6 []string
	for _, ip := range remoteIPs(a, b) {
		if strings.Contains(ip, ":") {
			v6 = append(v6, ip)
		} else {
			v4 = append(v4, ip)
		}
	}
	if len(v4) > 0 {
		fmt.Fprintf(buf, "ipv4_pool = [%s]\n", quoted(v4))
	}
	if len(v6) > 0 {
		fmt.Fprintf(buf, "ipv6_pool = [%s]\n", quoted(v6))
	}
}
func quoted(items []string) string {
	var out []string
	for _, v := range items {
		out = append(out, fmt.Sprintf("%q", v))
	}
	return strings.Join(out, ", ")
}

type binding struct {
	mode          string
	in, out       Host
	offset, index int
}
type topology struct {
	width   int
	managed []binding
	direct  []binding
}

// The same allocation drives preflight, rendering and every upgrade slot.
func (p Plan) topology() (topology, error) {
	var t topology
	units := map[string]int{}
	links := map[[2]string]bool{}
	for _, mode := range p.methods() {
		f := serviceprofile.FamilyFor(mode)
		offset := t.width
		if f == "" {
			t.width++
		}
		count := 0
		for _, a := range p.Entries {
			for _, b := range p.Exits {
				if !a.allows(mode) || !b.allows(mode) {
					continue
				}
				add := func(src, dst string) error {
					x, y := a, b
					x.IP, y.IP = src, dst
					links[[2]string{x.ID, y.ID}] = true
					count++
					if f == "" {
						t.direct = append(t.direct, binding{mode, x, y, offset, 0})
						return nil
					}
					units[x.ID]++
					units[y.ID]++
					if units[x.ID] > 64 || units[y.ID] > 64 {
						return errors.New("more than 64 managed links on a host")
					}
					t.managed = append(t.managed, binding{mode, x, y, t.width, len(t.managed)})
					t.width += 2
					return nil
				}
				switch f {
				case "":
					if len(remoteIPs(a, b)) > 0 {
						if e := add(a.IP, b.IP); e != nil {
							return t, e
						}
					}
				case serviceprofile.Kernel:
					for _, src := range a.addresses() {
						for _, dst := range b.addresses() {
							if compatible(src, dst) && tun.KernelUnderlay(mode, strings.Contains(src, ":")) {
								for i := range t.managed {
									other := &t.managed[i]
									if other.in.IP == src && other.out.IP == dst && tun.KernelClash(mode, other.mode) {
										return t, fmt.Errorf("%s and %s cannot join the same two servers", other.mode, mode)
									}
								}
								if e := add(src, dst); e != nil {
									return t, e
								}
							}
						}
					}
				case serviceprofile.Datagram:
					for _, src := range a.addresses() {
						if e := add(src, b.IP); e != nil {
							return t, e
						}
					}
				default:
					for _, dst := range b.addresses() {
						if e := add(a.IP, dst); e != nil {
							return t, e
						}
					}
				}
			}
		}
		if count == 0 {
			return t, fmt.Errorf("no compatible pair for %s", mode)
		}
	}
	if len(links) != len(p.Entries)*len(p.Exits) {
		return t, errors.New("every entry and exit pair must share a usable transport")
	}
	return t, nil
}
