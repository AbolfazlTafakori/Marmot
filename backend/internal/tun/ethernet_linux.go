package tun

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"strings"
	"time"

	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netlink/nl"
	"golang.org/x/sys/unix"
)

// ignoreEncapLimit omits the IPv6 destination option that many networks drop.
const ignoreEncapLimit = 1

// Attributes and flags netlink v1.3.1 does not name.
const (
	greERSPANIndex   = 21 // IFLA_GRE_ERSPAN_INDEX
	greERSPANVersion = 22 // IFLA_GRE_ERSPAN_VER
	sitISATAP        = 1  // SIT_ISATAP
)

// rawLink is a device whose options netlink v1.3.1 cannot express.
type rawLink struct {
	netlink.LinkAttrs
	kind     string
	src, dst netip.Addr
	key      uint32
	port     int
	// ethertype of what a bareudp device carries
	ethertype uint16
}

func (l *rawLink) Attrs() *netlink.LinkAttrs { return &l.LinkAttrs }
func (l *rawLink) Type() string              { return l.kind }

func ethernetLink(l Link, a netlink.LinkAttrs) (netlink.Link, error) {
	mode, src, dst := l.Mode, l.Src, l.Dst
	v6 := src.Is6()
	raw := &rawLink{LinkAttrs: a, kind: mode, src: src, dst: dst, key: l.Key, port: l.Port}
	if mode == "ip6gre-plain" && v6 {
		raw.kind = "ip6gre"
		return raw, nil
	}
	if !KernelUnderlay(mode, v6) {
		return nil, errors.New("unsupported kernel mode or mismatched address families")
	}
	switch mode {
	case "ip4ip6", "ip6ip6":
		if l.Local.Is6() != (mode == "ip6ip6") {
			break
		}
		proto := uint8(unix.IPPROTO_IPIP)
		if mode == "ip6ip6" {
			proto = unix.IPPROTO_IPV6
		}
		return &netlink.Ip6tnl{LinkAttrs: a, Local: src.AsSlice(), Remote: dst.AsSlice(), Ttl: 64, Proto: proto, Flags: ignoreEncapLimit}, nil
	case "gretap", "ip6gretap":
		return &netlink.Gretap{LinkAttrs: a, Local: src.AsSlice(), Remote: dst.AsSlice(), Ttl: 64, PMtuDisc: 1, IKey: l.Key, OKey: l.Key}, nil
	case "vxlan":
		return &netlink.Vxlan{LinkAttrs: a, SrcAddr: src.AsSlice(), Group: dst.AsSlice(), TTL: 64, UDPCSum: v6, VxlanId: int(l.Key), Port: l.Port}, nil
	case "geneve":
		return &netlink.Geneve{LinkAttrs: a, Remote: dst.AsSlice(), Ttl: 64, ID: l.Key, Dport: uint16(l.Port)}, nil
	case "bareudp":
		raw.ethertype = unix.ETH_P_IP
		if l.Local.Is6() {
			raw.ethertype = unix.ETH_P_IPV6
		}
		return raw, nil
	case "isatap", "6to4", "erspan", "ip6erspan", "l2tpv3":
		return raw, nil
	}
	return nil, errors.New("unsupported kernel mode or mismatched address families")
}

// addLink creates the device exclusively and returns how to remove it.
func addLink(link netlink.Link) (func() error, error) {
	raw, ok := link.(*rawLink)
	if !ok {
		if err := netlink.LinkAdd(link); err != nil {
			return nil, err
		}
		return func() error { return netlink.LinkDel(link) }, nil
	}
	remove := func() error { return netlink.LinkDel(raw) }
	var err error
	if raw.kind == "l2tpv3" {
		remove, err = addL2TP(raw)
	} else {
		err = addRaw(raw)
	}
	if err != nil {
		return nil, err
	}
	dev, err := netlink.LinkByName(raw.Name)
	if err != nil {
		return nil, errors.Join(err, remove())
	}
	raw.Index = dev.Attrs().Index
	return remove, nil
}

func addRaw(l *rawLink) error {
	req := nl.NewNetlinkRequest(unix.RTM_NEWLINK, unix.NLM_F_CREATE|unix.NLM_F_EXCL|unix.NLM_F_ACK)
	req.AddData(nl.NewIfInfomsg(unix.AF_UNSPEC))
	req.AddData(nl.NewRtAttr(unix.IFLA_IFNAME, nl.ZeroTerminated(l.Name)))
	info := nl.NewRtAttr(unix.IFLA_LINKINFO, nil)
	src, dst := l.src.AsSlice(), l.dst.AsSlice()
	be16 := func(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }
	kind := func(name string) *nl.RtAttr {
		info.AddRtAttr(nl.IFLA_INFO_KIND, nl.NonZeroTerminated(name))
		return info.AddRtAttr(nl.IFLA_INFO_DATA, nil)
	}
	switch l.kind {
	case "isatap", "6to4": // no remote: the driver reads it from the inner address
		data := kind("sit")
		data.AddRtAttr(nl.IFLA_IPTUN_LOCAL, src)
		data.AddRtAttr(nl.IFLA_IPTUN_TTL, nl.Uint8Attr(64))
		data.AddRtAttr(nl.IFLA_IPTUN_PMTUDISC, nl.Uint8Attr(1))
		data.AddRtAttr(nl.IFLA_IPTUN_PROTO, nl.Uint8Attr(unix.IPPROTO_IPV6))
		if l.kind == "isatap" {
			data.AddRtAttr(nl.IFLA_IPTUN_FLAGS, nl.Uint16Attr(sitISATAP))
		}
	case "bareudp":
		data := kind("bareudp")
		data.AddRtAttr(nl.IFLA_BAREUDP_PORT, be16(uint16(l.port)))
		data.AddRtAttr(nl.IFLA_BAREUDP_ETHERTYPE, be16(l.ethertype))
	default: // the GRE family
		key := binary.BigEndian.AppendUint32(nil, l.key)
		flags := uint16(nl.GRE_KEY)
		if l.key == 0 {
			flags = 0
		}
		data := kind(l.kind)
		if strings.HasSuffix(l.kind, "erspan") {
			flags |= nl.GRE_SEQ
			data.AddRtAttr(greERSPANVersion, nl.Uint8Attr(1))
			data.AddRtAttr(greERSPANIndex, nl.Uint32Attr(l.key))
		}
		data.AddRtAttr(nl.IFLA_GRE_LOCAL, src)
		data.AddRtAttr(nl.IFLA_GRE_REMOTE, dst)
		data.AddRtAttr(nl.IFLA_GRE_IKEY, key)
		data.AddRtAttr(nl.IFLA_GRE_OKEY, key)
		data.AddRtAttr(nl.IFLA_GRE_IFLAGS, be16(flags))
		data.AddRtAttr(nl.IFLA_GRE_OFLAGS, be16(flags))
		data.AddRtAttr(nl.IFLA_GRE_TTL, nl.Uint8Attr(64))
		if l.src.Is6() {
			data.AddRtAttr(nl.IFLA_GRE_FLAGS, nl.Uint32Attr(ignoreEncapLimit))
		} else {
			data.AddRtAttr(nl.IFLA_GRE_PMTUDISC, nl.Uint8Attr(1))
		}
	}
	req.AddData(info)
	_, err := req.Execute(unix.NETLINK_ROUTE, 0)
	return err
}

// linux/l2tp.h
const (
	l2tpVersion       = 1
	l2tpTunnelCreate  = 1
	l2tpTunnelDelete  = 2
	l2tpSessionCreate = 5
	l2tpPWType        = 1
	l2tpEncapType     = 2
	l2tpProtoVersion  = 7
	l2tpIfName        = 8
	l2tpConnID        = 9
	l2tpPeerConnID    = 10
	l2tpSessionID     = 11
	l2tpPeerSessionID = 12
	l2tpIPSource      = 24
	l2tpIPDest        = 25
	l2tpUDPSource     = 26
	l2tpUDPDest       = 27
	l2tpIP6Source     = 31
	l2tpIP6Dest       = 32
	l2tpEthernet      = 5
)

// addL2TP creates a static L2TPv3 tunnel with one Ethernet session, which
// has no control connection. Both sides use the same identifiers.
func addL2TP(l *rawLink) (func() error, error) {
	family, err := netlink.GenlFamilyGet("l2tp")
	if err != nil {
		return nil, err
	}
	call := func(cmd byte, attrs ...*nl.RtAttr) error {
		req := nl.NewNetlinkRequest(int(family.ID), unix.NLM_F_ACK)
		req.AddData(&nl.Genlmsg{Command: cmd, Version: l2tpVersion})
		for _, a := range attrs {
			req.AddData(a)
		}
		_, err := req.Execute(unix.NETLINK_GENERIC, 0)
		return err
	}
	id, port := nl.Uint32Attr(l.key), nl.Uint16Attr(uint16(l.port))
	from, to := l2tpIPSource, l2tpIPDest
	if l.src.Is6() {
		from, to = l2tpIP6Source, l2tpIP6Dest
	}
	err = call(l2tpTunnelCreate, nl.NewRtAttr(l2tpConnID, id), nl.NewRtAttr(l2tpPeerConnID, id),
		nl.NewRtAttr(l2tpProtoVersion, nl.Uint8Attr(3)), nl.NewRtAttr(l2tpEncapType, nl.Uint16Attr(0)),
		nl.NewRtAttr(from, l.src.AsSlice()), nl.NewRtAttr(to, l.dst.AsSlice()),
		nl.NewRtAttr(l2tpUDPSource, port), nl.NewRtAttr(l2tpUDPDest, port))
	if err != nil {
		return nil, err
	}
	// Deleting the tunnel deletes its session and device, a moment later.
	remove := func() error {
		err := call(l2tpTunnelDelete, nl.NewRtAttr(l2tpConnID, id))
		for range 100 {
			if _, gone := netlink.LinkByName(l.Name); gone != nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		return err
	}
	err = call(l2tpSessionCreate, nl.NewRtAttr(l2tpConnID, id), nl.NewRtAttr(l2tpSessionID, id),
		nl.NewRtAttr(l2tpPeerSessionID, id), nl.NewRtAttr(l2tpPWType, nl.Uint16Attr(l2tpEthernet)),
		nl.NewRtAttr(l2tpIfName, nl.ZeroTerminated(l.Name)))
	if err != nil {
		return nil, errors.Join(err, remove())
	}
	return remove, nil
}
