package provision

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/google/uuid"

	"marmot/internal/serviceprofile"
	"marmot/internal/transport"
)

type endpoint struct {
	name    string
	port    int
	options string
}
type layout struct {
	listen []endpoint
	dial   map[string][]endpoint
	files  files
	units  []string
	admin  bool
}

// Modes returns the built-in transports and the profile engines known to this controller.
func Modes() []string {
	modes := []string{"tcp+udp"}
	for _, name := range transport.Names() {
		if !serviceprofile.Managed(name) {
			modes = append(modes, name)
		}
	}
	return append(modes, serviceprofile.Modes()...)
}

func (p Plan) width() int {
	if p.Mode == "" || p.Mode == "tcp+udp" {
		return 2
	}
	if serviceprofile.FamilyFor(p.Mode) != "" {
		return len(p.Entries) * len(p.Exits) * 2
	}
	return 1
}

func (p Plan) compile() (map[string]*layout, error) {
	return p.compileSlot(0)
}
func (p Plan) capacity() int {
	return (65536 - int(p.TransportPort)) / max(1, p.width())
}
func (p Plan) compileSlot(slot int) (map[string]*layout, error) {
	if slot != 0 {
		if slot < 0 || slot >= p.capacity() {
			return nil, errors.New("generation port range unavailable")
		}
		p.TransportPort += uint16(slot * p.width())
		if err := p.Validate(""); err != nil {
			return nil, err
		}
	}
	result := map[string]*layout{}
	for _, h := range p.hosts() {
		result[h.ID] = &layout{files: files{}, dial: map[string][]endpoint{}}
	}
	family := serviceprofile.FamilyFor(p.Mode)
	if family == "" {
		modes := []string{p.Mode}
		if p.Mode == "" || p.Mode == "tcp+udp" {
			modes = []string{"tcp", "udp"}
		}
		for _, out := range p.Exits {
			for i, mode := range modes {
				ep := endpoint{mode, int(p.TransportPort) + i, ""}
				client := ep
				if slices.Contains([]string{"https", "http2", "masque"}, mode) {
					a, b, err := credentials(mode)
					if err != nil {
						return nil, err
					}
					result[out.ID].files["cert.pem"] = b["cert.pem"]
					result[out.ID].files["key.pem"] = b["key.pem"]
					ep.options = "options = { cert_file = \"fleet/cert.pem\", key_file = \"fleet/key.pem\" }\n"
					client.options = fmt.Sprintf("options = { sni = \"marmot.internal\", ca_pem = %q }\n", a["ca.pem"])
				}
				result[out.ID].listen = append(result[out.ID].listen, ep)
				for _, in := range p.Entries {
					l := result[in.ID]
					l.dial[out.ID] = append(l.dial[out.ID], client)
				}
			}
		}
		return result, nil
	}
	for i, in := range p.Entries {
		for j, out := range p.Exits {
			idx := i*len(p.Exits) + j
			if err := p.pair(result[in.ID], result[out.ID], family, in, out, idx, slot); err != nil {
				return nil, err
			}
		}
	}
	return result, nil
}

func (p Plan) pair(a, b *layout, f serviceprofile.Family, in, out Host, n, slot int) error {
	outer := int(p.TransportPort) + 2*n
	inner := outer + 1
	name := fmt.Sprintf("marmot-%s@link%d", f, n)
	if f == serviceprofile.Kernel {
		// The supervisor owns this interface for its full lifetime.
		outer -= slot * p.width()
	} else {
		// Preserve existing device and address assignments for slots 0..3.
		if slot < 4 {
			n += slot * 64
		} else {
			n += 256 + (slot-4)*len(p.Entries)*len(p.Exits)
		}
	}
	socket := func(ip string, port int) string {
		return netip.AddrPortFrom(netip.MustParseAddr(ip), uint16(port)).String()
	}
	loop := socket("127.0.0.1", inner)
	left, right := fmt.Sprintf("10.%d.%d.1", 253-n/256, n%256), fmt.Sprintf("10.%d.%d.2", 253-n/256, n%256)
	if p.Mode == "sit" {
		left, right = fmt.Sprintf("fd73:%x::1", n), fmt.Sprintf("fd73:%x::2", n)
	}
	if slices.Contains([]string{in.IP, out.IP}, left) || slices.Contains([]string{in.IP, out.IP}, right) {
		return errors.New("underlay overlaps internal addresses")
	}
	x := serviceprofile.Profile{Role: "client", Mode: p.Mode, Device: fmt.Sprintf("mmt%d", n), MTU: 1380, Addr: socket(out.IP, outer), Local: left, Peer: right}
	y := x
	y.Role = "server"
	y.Local, y.Peer = right, left
	y.Addr = socket(out.IP, outer)
	target, wire := right, "managed-tcp"
	switch f {
	case serviceprofile.Kernel:
		x.Source, x.Addr = in.IP, out.IP
		y.Source, y.Addr = out.IP, in.IP
		if p.Mode == "fou-gre" || p.Mode == "gue-ipip" {
			x.KernelPort = outer
			y.KernelPort = outer
		}
		if p.Mode == "xgre" {
			x.GREKey = uint32(n + 1)
			y.GREKey = x.GREKey
		}
	case serviceprofile.Tunnel:
		// A loopback-only TUN cannot cross hosts without a carrier.
		if p.Mode == "tun" {
			x.Mode, y.Mode = "direct-tls", "direct-tls"
		}
		if p.Mode == "direct-masque" {
			x.MTU, y.MTU = 1100, 1100
		}
	case serviceprofile.AWG:
		y.Addr = socket("0.0.0.0", outer)
		x.Keepalive = 20
	case serviceprofile.Carrier:
		id, err := uuid.NewRandom()
		if err != nil {
			return err
		}
		x = serviceprofile.Profile{Mode: p.Mode, Role: "client", Addr: loop, Peer: socket(out.IP, outer), ServerName: "marmot.internal", ID: id.String()}
		if p.Mode == "xhttp" {
			x.Path = "/marmot"
		}
		y = x
		y.Role = "server"
		y.Addr, y.Peer = x.Peer, loop
		target = "127.0.0.1"
	case serviceprofile.Datagram:
		x = serviceprofile.Profile{Mode: p.Mode, Role: "server", Addr: socket(in.IP, outer), Peer: loop}
		y = x
		y.Role = "client"
		target, wire = "127.0.0.1", "managed-udp"
	}
	if err := x.Validate(name); err != nil {
		return err
	}
	if err := y.Validate(name); err != nil {
		return err
	}
	first, second, err := credentials(p.Mode)
	if err != nil {
		return err
	}
	add := func(l *layout, v serviceprofile.Profile, data files) {
		raw, _ := json.Marshal(v)
		l.files[name+".json"] = raw
		for file, content := range data {
			l.files[name+"/"+file] = content
		}
		l.units = append(l.units, name)
		l.admin = f != serviceprofile.Carrier && f != serviceprofile.Datagram
	}
	add(a, x, first)
	add(b, y, second)
	a.dial[out.ID] = []endpoint{{wire, inner, fmt.Sprintf("options = { profile = %q, target = %q }\n", name, target)}}
	b.listen = append(b.listen, endpoint{wire, inner, fmt.Sprintf("options = { profile = %q }\n", name)})
	return nil
}

func (l *layout) assets() ([]byte, error) {
	if len(l.units) > 0 {
		l.files["units"] = []byte(strings.Join(l.units, " "))
		if l.admin {
			l.files["admin"] = []byte("yes")
		}
	}
	return l.files.archive()
}
