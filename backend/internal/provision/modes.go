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
	"marmot/internal/transport/rawip"
	"marmot/internal/tun"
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
	raw    bool // a carrier here opens raw sockets
	// peers names the far host of each link whose secret both ends compute
	// from their identities.
	peers map[string]string
}

// rawCarrier reports the transports that need CAP_NET_RAW and CAP_NET_ADMIN.
func rawCarrier(mode string) bool { return rawip.Is(mode) }

// Modes returns the built-in transports and the profile engines known to this controller.
func Modes() []string {
	modes := []string{"tcp+udp"}
	for _, name := range transport.Names() {
		if !serviceprofile.Managed(name) {
			modes = append(modes, name)
		}
	}
	for _, m := range serviceprofile.Modes() {
		// naive is an administrator-run external proxy, configured by hand
		// with a real domain and the binary, not auto-provisioned in a fleet.
		if serviceprofile.FamilyFor(m) != serviceprofile.Naive {
			modes = append(modes, m)
		}
	}
	return modes
}

// PortWidth includes private ports allocated to managed links.
func (p Plan) PortWidth() int { return p.width() }
func (p Plan) width() int {
	t, _ := p.topology()
	return t.width
}
func (p Plan) compile() (map[string]*layout, error) { return p.compileSlot(0) }
func (p Plan) capacity() int                        { return (65536 - int(p.TransportPort)) / max(1, p.width()) }

func (p Plan) compileSlot(slot int) (map[string]*layout, error) {
	return p.compileAllocated(slot, nil)
}
func (p Plan) compileAllocated(slot int, kernel map[string]kernelLease) (map[string]*layout, error) {
	if e := p.Validate(""); e != nil {
		return nil, e
	}
	t, err := p.topology()
	if err != nil {
		return nil, err
	}
	if slot < 0 || slot >= (65536-int(p.TransportPort))/t.width {
		return nil, errors.New("generation port range unavailable")
	}
	base := int(p.TransportPort) + slot*t.width
	if slot > 0 && !p.available(slot) {
		return nil, errors.New("reserved generation ports")
	}
	result := map[string]*layout{}
	for _, h := range p.hosts() {
		result[h.ID] = &layout{files: files{}, dial: map[string][]endpoint{}}
	}
	// All entries dialing the same listener must trust exactly the same root.
	clients := map[string]map[int]endpoint{}
	for i := range t.direct {
		link := &t.direct[i]
		out := link.out.ID
		if clients[out] == nil {
			clients[out] = map[int]endpoint{}
		}
		client, exists := clients[out][link.offset]
		if !exists {
			ep := endpoint{link.mode, base + link.offset, ""}
			client = ep
			if slices.Contains([]string{"https", "http2", "masque"}, link.mode) {
				a, b, e := credentials(link.mode)
				if e != nil {
					return nil, e
				}
				prefix := ""
				if len(p.ExtraModes) > 0 {
					prefix = link.mode + "/"
				}
				for _, file := range []string{"cert.pem", "key.pem"} {
					result[out].files[prefix+file] = b[file]
				}
				ep.options = fmt.Sprintf("options = { cert_file = %q, key_file = %q }\n", "fleet/"+prefix+"cert.pem", "fleet/"+prefix+"key.pem")
				client.options = fmt.Sprintf("options = { sni = \"marmot.internal\", ca_pem = %q }\n", a["ca.pem"])
			}
			result[out].listen = append(result[out].listen, ep)
			clients[out][link.offset] = client
		}
		l := result[link.in.ID]
		if rawCarrier(link.mode) {
			l.raw, result[out].raw = true, true
		}
		l.dial[out] = append(l.dial[out], client)
	}
	for i := range t.managed {
		link := &t.managed[i]
		q := p
		q.Mode = link.mode
		outer := base + link.offset
		f := serviceprofile.FamilyFor(q.Mode)
		id := deviceIndex(slot, link.index, len(t.managed))
		if f == serviceprofile.Kernel {
			id, outer = link.index, int(p.TransportPort)+link.offset
			if k, ok := kernel[link.key()]; ok {
				id, outer = k.Device, k.Port
				link.index = id
			}
		}
		if e := q.pair(result[link.in.ID], result[link.out.ID], f, link, outer, base+link.offset+1, id); e != nil {
			return nil, e
		}
	}
	return result, nil
}

func (p Plan) pair(a, b *layout, f serviceprofile.Family, link *binding, outer, inner, n int) error {
	in, out := link.in, link.out
	name := fmt.Sprintf("marmot-%s@link%d", f, link.index)
	socket := func(ip string, port int) string {
		return netip.AddrPortFrom(netip.MustParseAddr(ip), uint16(port)).String()
	}
	loop := socket("127.0.0.1", inner)
	left, right := fmt.Sprintf("10.%d.%d.1", 253-n/256, n%256), fmt.Sprintf("10.%d.%d.2", 253-n/256, n%256)
	switch {
	case p.Mode == "isatap":
		left = tun.ISATAPAddr(uint16(n), netip.MustParseAddr(in.IP)).String()
		right = tun.ISATAPAddr(uint16(n), netip.MustParseAddr(out.IP)).String()
	case p.Mode == "6to4":
		left = tun.SixToFour(netip.MustParseAddr(in.IP)).String()
		right = tun.SixToFour(netip.MustParseAddr(out.IP)).String()
	case tun.KernelNeedsIPv6Link(p.Mode):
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
		if tun.KernelPort(p.Mode) {
			x.KernelPort = outer
			y.KernelPort = outer
		}
		if tun.KernelKey(p.Mode) {
			x.GREKey = tun.KernelID(p.Mode, n)
			y.GREKey = x.GREKey
		}
	case serviceprofile.Tunnel:
		// A loopback-only TUN cannot cross hosts without a carrier.
		if p.Mode == "tun" {
			x.Mode, y.Mode = "direct-tls", "direct-tls"
		}
		if x.Mode == "direct-tls" || x.Mode == "direct-ws" {
			// This private point-to-point link carries managed TCP only.
			// TLS frames a byte stream, so the outer TCP stack segments
			// to its own MSS. Avoid a TUN syscall and a TLS record per
			// Ethernet-sized fragment on both sides of the link.
			x.MTU, y.MTU = 9000, 9000
		} else if p.Mode == "direct-masque" {
			x.MTU, y.MTU = 1100, 1100
		}
	case serviceprofile.AWG:
		y.Addr = socket("0.0.0.0", outer)
		x.Keepalive = 20
		if p.Mode == "awg" {
			word, err := uuid.NewRandom()
			if err != nil {
				return err
			}
			x.Obfuscation, y.Obfuscation = word.String(), word.String()
		}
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
	add := func(l *layout, v serviceprofile.Profile, data files, far Host) {
		if tun.KernelSecret(p.Mode) {
			if l.peers == nil {
				l.peers = map[string]string{}
			}
			l.peers[name] = far.ID
		}
		raw, _ := json.Marshal(v)
		l.files[name+".json"] = raw
		for file, content := range data {
			l.files[name+"/"+file] = content
		}
		l.units = append(l.units, name)
		l.raw = l.raw || tun.KernelRaw(p.Mode)
		l.admin = l.admin || f != serviceprofile.Carrier && f != serviceprofile.Datagram
	}
	add(a, x, first, out)
	add(b, y, second, in)
	a.dial[out.ID] = append(a.dial[out.ID], endpoint{wire, inner, fmt.Sprintf("options = { profile = %q, target = %q }\n", name, target)})
	b.listen = append(b.listen, endpoint{wire, inner, fmt.Sprintf("options = { profile = %q }\n", name)})
	return nil
}

func (l *layout) assets(keys map[string]string) ([]byte, error) {
	for name, peer := range l.peers {
		l.files[name+"/peer"] = []byte(keys[peer])
	}
	if len(l.units) > 0 {
		l.files["units"] = []byte(strings.Join(l.units, " "))
		if l.admin {
			l.files["admin"] = []byte("yes")
		}
	}
	if l.raw {
		l.files["raw"] = []byte("yes")
	}
	return l.files.archive()
}
