package tun

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"

	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netlink/nl"
	"golang.org/x/sys/unix"

	"marmot/internal/ipsec"
)

// kernelDevice describes the device of a mode that needs only one.
func kernelDevice(l Link) (netlink.Link, error) {
	a := netlink.NewLinkAttrs()
	a.Name = l.Name
	src, dst := l.Src, l.Dst
	switch {
	case l.Mode == "gre" && src.Is4(), l.Mode == "ip6gre" && src.Is6():
		return &netlink.Gretun{LinkAttrs: a, Local: src.AsSlice(), Remote: dst.AsSlice(), Ttl: 64, PMtuDisc: 1, IKey: l.Key, OKey: l.Key}, nil
	case l.Mode == "xgre" && src.Is4():
		// TOS 1 selects inheritance from the inner IP packet on Linux.
		return &netlink.Gretun{LinkAttrs: a, Local: src.AsSlice(), Remote: dst.AsSlice(), Ttl: 255, Tos: 1, IKey: l.Key, OKey: l.Key}, nil
	case l.Mode == "ipip" && src.Is4() && l.Local.Is4():
		return &netlink.Iptun{LinkAttrs: a, Local: src.AsSlice(), Remote: dst.AsSlice(), Ttl: 64, PMtuDisc: 1, Proto: unix.IPPROTO_IPIP}, nil
	case l.Mode == "sit" && src.Is4() && l.Local.Is6():
		return &netlink.Sittun{LinkAttrs: a, Local: src.AsSlice(), Remote: dst.AsSlice(), Ttl: 64, PMtuDisc: 1, Proto: unix.IPPROTO_IPV6}, nil
	}
	return ethernetLink(l, a)
}

// encapPlan binds one UDP listener per instance. Both peers must agree
// on the port. No existing host listener may be adopted or deleted.
// Linux binds these ports on all addresses in the network namespace.
func encapPlan(mode string, port int) (string, *netlink.Fou, error) {
	f := &netlink.Fou{Family: unix.AF_INET, Port: port, EncapType: netlink.FOU_ENCAP_DIRECT}
	base := "ipip"
	switch mode {
	case "fou-gre":
		base, f.Protocol = "gre", unix.IPPROTO_GRE
	case "fou-ipip":
		f.Protocol = unix.IPPROTO_IPIP
	case "gue-ipip":
		f.EncapType = netlink.FOU_ENCAP_GUE
	default:
		if port != 0 && !kernelModes[mode].port {
			return "", nil, errors.New("this mode takes no UDP port")
		}
		return mode, nil, nil
	}
	if port < 1024 || port > 65535 {
		return "", nil, errors.New("kernel UDP port must be 1024..65535")
	}
	return base, f, nil
}

// owned collects what a link created, to be removed in the reverse order.
type owned []func() error

func (o *owned) add(f func() error) { *o = append(*o, f) }

func (o *owned) close() (err error) {
	for i := len(*o) - 1; i >= 0; i-- {
		err = errors.Join(err, (*o)[i]())
	}
	return err
}

// Run owns the link until cancellation; ready is called once it and its
// routes are installed. Device creation is exclusive: a pre-existing
// interface is never replaced or deleted.
func (l Link) Run(ctx context.Context, ready func()) (err error) {
	if err := l.Validate(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var o owned
	defer func() { err = errors.Join(err, o.close()) }()
	var failed <-chan error
	switch l.Mode {
	case "eoip", "etherip":
		failed, err = l.ethernet(&o)
	case "gre-ecmp":
		err = l.lanes(&o)
	case "ipsec", "ipsec-udp":
		// The policy comes first: nothing may leave in the clear.
		var sa *ipsec.Pair
		sa, err = ipsec.Open(ipsec.Config{Local: l.Src, Peer: l.Dst, Port: l.Port, UDP: l.Mode == "ipsec-udp", Key: l.Key, Secret: l.Secret, Client: l.Client})
		if err != nil {
			break
		}
		o.add(sa.Close)
		failed = sa.Failed()
		base := l
		base.Mode, base.Port = "gre", 0
		if l.Src.Is6() {
			base.Mode = "ip6gre-plain"
		}
		err = base.device(&o, Routes{})
	default:
		layers := l.layers()
		for i := range layers {
			if err = layers[i].device(&o, Routes{}); err != nil {
				break
			}
		}
	}
	if err != nil {
		return fmt.Errorf("%s link: %w", l.Mode, err)
	}
	ready()
	select {
	case <-ctx.Done():
		return nil
	case err := <-failed:
		return fmt.Errorf("%s link: %w", l.Mode, err)
	}
}

// layers lists the devices of l from the bottom up.
func (l Link) layers() []Link {
	lower, upper := l, l
	lower.Name = "u-" + l.Name[:min(len(l.Name), 13)]
	switch l.Mode {
	case "6to4-gre", "6to4-ipip":
		lower.Mode, lower.Local, lower.Peer = "sit", SixToFour(l.Src), SixToFour(l.Dst)
		lower.MTU = max(l.MTU+KernelOverhead(l.Mode), 1280)
		upper.Mode = "ip4ip6"
		if l.Mode == "6to4-gre" {
			upper.Mode = "ip6gre-plain"
		}
	case "xgre-ipip":
		lower.Mode = "xgre"
		lower.Local, lower.Peer = lowerPair(l.Key, l.Src, l.Dst)
		lower.MTU = l.MTU + 20
		upper.Mode, upper.Key = "ipip", 0
	default:
		return []Link{l}
	}
	upper.Src, upper.Dst = lower.Local, lower.Peer
	return []Link{lower, upper}
}

// device creates one device with its address and route.
func (l Link) device(o *owned, routes Routes) error {
	mode := l.Mode
	base, listener, err := encapPlan(mode, l.Port)
	if err != nil {
		return err
	}
	l.Mode = base
	link, err := kernelDevice(l)
	if err != nil {
		return err
	}
	if listener != nil {
		port := uint16(l.Port)
		switch d := link.(type) {
		case *netlink.Gretun:
			d.EncapType, d.EncapDport = uint16(listener.EncapType), port
		case *netlink.Iptun:
			d.EncapType, d.EncapDport = uint16(listener.EncapType), port
		default:
			return errors.New("incompatible UDP encapsulation")
		}
		if err := addUDPListener(*listener, port); err != nil {
			return fmt.Errorf("listen for %s: %w", mode, err)
		}
		o.add(func() error { return netlink.FouDel(*listener) })
	}
	if err := create(o, link); err != nil {
		return err
	}
	if mode == "bareudp" { // the route, not the device, names the far server
		if err := addressLink(link, l.Local, l.Local.BitLen(), l.MTU); err != nil {
			return err
		}
		route := linkRoute(netip.PrefixFrom(l.Peer, l.Peer.BitLen()), l.Local)
		route.LinkIndex, route.Encap = link.Attrs().Index, &ipEncap{src: l.Src, dst: l.Dst}
		return netlink.RouteAdd(route)
	}
	bits := l.Local.BitLen()
	switch mode {
	case "isatap":
		bits = 64 // the driver drops senders outside the prefix of its own address
	case "6to4":
		bits = 16
	}
	return configureLink(link, l.Local, l.Peer, bits, l.MTU, routes)
}

func create(o *owned, link netlink.Link) error {
	remove, err := addLink(link)
	if err != nil {
		return fmt.Errorf("create %s: %w", link.Attrs().Name, err)
	}
	o.add(remove)
	if link.Attrs().Index <= 0 {
		return errors.New("kernel did not return interface index")
	}
	return nil
}

// lanes joins several keyed GRE devices with one multipath route, so that
// the connections inside spread over flows the network can tell apart.
func (l Link) lanes(o *owned) error {
	route := linkRoute(netip.PrefixFrom(l.Peer, l.Peer.BitLen()), l.Local)
	family := "ipv4"
	if l.Local.Is6() {
		family, route.Scope = "ipv6", netlink.SCOPE_UNIVERSE
	}
	// By default Linux picks a lane by address alone, which is the same for
	// everything here. Ports have to count as well.
	policy := "/proc/sys/net/" + family + "/fib_multipath_hash_policy"
	if b, err := os.ReadFile(policy); err == nil && strings.TrimSpace(string(b)) == "0" {
		if err := os.WriteFile(policy, []byte("1"), 0); err != nil {
			return fmt.Errorf("spread connections over lanes: %w", err)
		}
	}
	for i := range uint32(greLanes) {
		lane := l
		lane.Mode, lane.Key = "gre", l.Key|i<<laneShift
		if i > 0 {
			lane.Name = fmt.Sprintf("%s-%d", l.Name[:min(len(l.Name), 13)], i)
		}
		link, err := kernelDevice(lane)
		if err != nil {
			return err
		}
		if err := create(o, link); err != nil {
			return err
		}
		if i == 0 {
			err = addressLink(link, l.Local, l.Local.BitLen(), l.MTU)
		} else if err = netlink.LinkSetMTU(link, l.MTU); err == nil {
			err = netlink.LinkSetUp(link)
		}
		if err != nil {
			return err
		}
		hop := &netlink.NexthopInfo{LinkIndex: link.Attrs().Index}
		if l.Local.Is6() { // IPv6 has no lanes without a gateway; a tunnel does not look at it
			hop.Gw = net.ParseIP("fe80::1")
		}
		route.MultiPath = append(route.MultiPath, hop)
	}
	return netlink.RouteAdd(route)
}

// ipEncap is the tunnel header a route asks a bareudp device to write.
type ipEncap struct{ src, dst netip.Addr }

// Type implements netlink.Encap.
func (e *ipEncap) Type() int {
	if e.dst.Is6() {
		return nl.LWTUNNEL_ENCAP_IP6
	}
	return nl.LWTUNNEL_ENCAP_IP
}

// Encode implements netlink.Encap. Both families number these alike.
func (e *ipEncap) Encode() ([]byte, error) {
	var b []byte
	for _, a := range []*nl.RtAttr{
		nl.NewRtAttr(nl.LWTUNNEL_IP6_DST, e.dst.AsSlice()),
		nl.NewRtAttr(nl.LWTUNNEL_IP6_SRC, e.src.AsSlice()),
		nl.NewRtAttr(nl.LWTUNNEL_IP6_HOPLIMIT, nl.Uint8Attr(64)),
	} {
		b = append(b, a.Serialize()...)
	}
	return b, nil
}

// Decode implements netlink.Encap; the routes are never read back.
func (*ipEncap) Decode([]byte) error { return errors.ErrUnsupported }

func (e *ipEncap) String() string { return e.src.String() + " to " + e.dst.String() }

// Equal implements netlink.Encap.
func (e *ipEncap) Equal(x netlink.Encap) bool {
	o, ok := x.(*ipEncap)
	return ok && *o == *e
}

// GUE identifies the inner protocol in its own header. netlink v1.3.1
// includes an explicit zero IPPROTO attribute for GUE, which Linux kernels
// with strict attribute validation reject with ERANGE. Omit it entirely.
func addUDPListener(f netlink.Fou, port uint16) error {
	if f.EncapType != netlink.FOU_ENCAP_GUE {
		return netlink.FouAdd(f)
	}
	family, err := netlink.GenlFamilyGet(netlink.FOU_GENL_NAME)
	if err != nil {
		return err
	}
	req := nl.NewNetlinkRequest(int(family.ID), unix.NLM_F_ACK)
	req.AddRawData([]byte{netlink.FOU_CMD_ADD, 1, 0, 0})
	req.AddRawData(nl.NewRtAttr(netlink.FOU_ATTR_PORT, binary.BigEndian.AppendUint16(nil, port)).Serialize())
	req.AddRawData(nl.NewRtAttr(netlink.FOU_ATTR_TYPE, []byte{netlink.FOU_ENCAP_GUE}).Serialize())
	req.AddRawData(nl.NewRtAttr(netlink.FOU_ATTR_AF, []byte{unix.AF_INET}).Serialize())
	_, err = req.Execute(unix.NETLINK_GENERIC, 0)
	return err
}
