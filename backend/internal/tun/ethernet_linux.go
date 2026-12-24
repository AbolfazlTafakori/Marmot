package tun

import (
	"encoding/binary"
	"errors"
	"net/netip"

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
}

func (l *rawLink) Attrs() *netlink.LinkAttrs { return &l.LinkAttrs }
func (l *rawLink) Type() string              { return l.kind }

func ethernetLink(mode string, a netlink.LinkAttrs, src, dst, local netip.Addr) (netlink.Link, error) {
	v6 := src.Is6()
	if !KernelUnderlay(mode, v6) {
		return nil, errors.New("unsupported kernel mode or mismatched address families")
	}
	switch mode {
	case "ip4ip6", "ip6ip6":
		if local.Is6() != (mode == "ip6ip6") {
			break
		}
		proto := uint8(unix.IPPROTO_IPIP)
		if mode == "ip6ip6" {
			proto = unix.IPPROTO_IPV6
		}
		return &netlink.Ip6tnl{LinkAttrs: a, Local: src.AsSlice(), Remote: dst.AsSlice(), Ttl: 64, Proto: proto, Flags: ignoreEncapLimit}, nil
	case "gretap", "ip6gretap":
		return &netlink.Gretap{LinkAttrs: a, Local: src.AsSlice(), Remote: dst.AsSlice(), Ttl: 64, PMtuDisc: 1}, nil
	case "vxlan":
		return &netlink.Vxlan{LinkAttrs: a, SrcAddr: src.AsSlice(), Group: dst.AsSlice(), TTL: 64, UDPCSum: v6}, nil
	case "geneve":
		return &netlink.Geneve{LinkAttrs: a, Remote: dst.AsSlice(), Ttl: 64}, nil
	case "isatap", "erspan", "l2tpv3":
		return &rawLink{LinkAttrs: a, kind: mode, src: src, dst: dst}, nil
	}
	return nil, errors.New("unsupported kernel mode or mismatched address families")
}

// setLinkID applies the identifier and port of the modes that keep them in
// the device itself.
func setLinkID(link netlink.Link, key uint32, port int) {
	switch l := link.(type) {
	case *netlink.Gretap:
		l.IKey, l.OKey = key, key
	case *netlink.Vxlan:
		l.VxlanId, l.Port = int(key), port
	case *netlink.Geneve:
		l.ID, l.Dport = key, uint16(port) //nolint:gosec // validated range
	case *rawLink:
		l.key, l.port = key, port
	}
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
	if l.kind == "isatap" {
		info.AddRtAttr(nl.IFLA_INFO_KIND, nl.NonZeroTerminated("sit"))
		data := info.AddRtAttr(nl.IFLA_INFO_DATA, nil)
		data.AddRtAttr(nl.IFLA_IPTUN_LOCAL, src)
		data.AddRtAttr(nl.IFLA_IPTUN_TTL, nl.Uint8Attr(64))
		data.AddRtAttr(nl.IFLA_IPTUN_PMTUDISC, nl.Uint8Attr(1))
		data.AddRtAttr(nl.IFLA_IPTUN_PROTO, nl.Uint8Attr(unix.IPPROTO_IPV6))
		data.AddRtAttr(nl.IFLA_IPTUN_FLAGS, nl.Uint16Attr(sitISATAP))
	} else {
		be16 := func(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }
		key := binary.BigEndian.AppendUint32(nil, l.key)
		flags := be16(uint16(nl.GRE_KEY | nl.GRE_SEQ))
		info.AddRtAttr(nl.IFLA_INFO_KIND, nl.NonZeroTerminated("erspan"))
		data := info.AddRtAttr(nl.IFLA_INFO_DATA, nil)
		data.AddRtAttr(nl.IFLA_GRE_LOCAL, src)
		data.AddRtAttr(nl.IFLA_GRE_REMOTE, dst)
		data.AddRtAttr(nl.IFLA_GRE_IKEY, key)
		data.AddRtAttr(nl.IFLA_GRE_OKEY, key)
		data.AddRtAttr(nl.IFLA_GRE_IFLAGS, flags)
		data.AddRtAttr(nl.IFLA_GRE_OFLAGS, flags)
		data.AddRtAttr(nl.IFLA_GRE_TTL, nl.Uint8Attr(64))
		data.AddRtAttr(nl.IFLA_GRE_PMTUDISC, nl.Uint8Attr(1))
		data.AddRtAttr(greERSPANVersion, nl.Uint8Attr(1))
		data.AddRtAttr(greERSPANIndex, nl.Uint32Attr(l.key))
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
	id, port := nl.Uint32Attr(l.key), nl.Uint16Attr(uint16(l.port)) //nolint:gosec // validated range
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
	// Deleting the tunnel deletes its session and device.
	remove := func() error { return call(l2tpTunnelDelete, nl.NewRtAttr(l2tpConnID, id)) }
	err = call(l2tpSessionCreate, nl.NewRtAttr(l2tpConnID, id), nl.NewRtAttr(l2tpSessionID, id),
		nl.NewRtAttr(l2tpPeerSessionID, id), nl.NewRtAttr(l2tpPWType, nl.Uint16Attr(l2tpEthernet)),
		nl.NewRtAttr(l2tpIfName, nl.ZeroTerminated(l.Name)))
	if err != nil {
		return nil, errors.Join(err, remove())
	}
	return remove, nil
}
