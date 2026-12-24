package tun

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"

	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netlink/nl"
	"golang.org/x/sys/unix"
)

func kernelLink(mode, name string, src, dst, local, peer netip.Addr, mtu int) (netlink.Link, error) {
	if err := validateEndpoints(name, src, dst, local, peer, mtu); err != nil {
		return nil, err
	}
	a := netlink.NewLinkAttrs()
	a.Name = name
	switch {
	case mode == "gre" && src.Is4(), mode == "ip6gre" && src.Is6():
		return &netlink.Gretun{LinkAttrs: a, Local: src.AsSlice(), Remote: dst.AsSlice(), Ttl: 64, PMtuDisc: 1}, nil
	case mode == "ipip" && src.Is4() && local.Is4():
		return &netlink.Iptun{LinkAttrs: a, Local: src.AsSlice(), Remote: dst.AsSlice(), Ttl: 64, PMtuDisc: 1, Proto: unix.IPPROTO_IPIP}, nil
	case mode == "sit" && src.Is4() && local.Is6():
		return &netlink.Sittun{LinkAttrs: a, Local: src.AsSlice(), Remote: dst.AsSlice(), Ttl: 64, PMtuDisc: 1, Proto: unix.IPPROTO_IPV6}, nil
	}
	return ethernetLink(mode, a, src, dst, local)
}

// Kernel owns an unencrypted Linux point-to-point link until cancellation.
// LinkAdd is exclusive. Never replace or delete a pre-existing interface.
func Kernel(ctx context.Context, mode, name string, src, dst, local, peer netip.Addr, mtu int) (err error) {
	return KernelUDP(ctx, mode, name, src, dst, local, peer, mtu, 0)
}

// encapPlan binds one UDP listener per instance. Both peers must agree
// on the port. No existing host listener may be adopted or deleted.
func encapPlan(mode string, port int) (string, *netlink.Fou, error) {
	if mode != "fou-gre" && mode != "gue-ipip" {
		if port != 0 && !kernelModes[mode].port {
			return "", nil, errors.New("this mode takes no UDP port")
		}
		return mode, nil, nil
	}
	if port < 1024 || port > 65535 {
		return "", nil, errors.New("kernel UDP port must be 1024..65535")
	}
	f := &netlink.Fou{Family: unix.AF_INET, Port: port}
	if mode == "fou-gre" {
		f.EncapType = netlink.FOU_ENCAP_DIRECT
		f.Protocol = unix.IPPROTO_GRE
		return "gre", f, nil
	}
	f.EncapType = netlink.FOU_ENCAP_GUE
	return "ipip", f, nil
}

// KernelUDP also supports IPv4 underlays using Linux FOU or GUE.
// Linux binds these ports on all addresses in the network namespace.
func KernelUDP(ctx context.Context, mode, name string, src, dst, local, peer netip.Addr, mtu, port int) (err error) {
	return KernelKeyed(ctx, mode, name, src, dst, local, peer, mtu, port, 0)
}

// KernelKeyed adds a 32-bit GRE tunnel identifier. It is not authentication.
func KernelKeyed(ctx context.Context, mode, name string, src, dst, local, peer netip.Addr, mtu, port int, key uint32) (err error) {
	return KernelReady(ctx, mode, name, src, dst, local, peer, mtu, port, key, func() {})
}

// KernelReady signals readiness only after the link and its routes are installed.
func KernelReady(ctx context.Context, mode, name string, src, dst, local, peer netip.Addr, mtu, port int, key uint32, ready func()) (err error) {
	if err := ValidateKernel(mode, name, src, dst, local, peer, mtu, port, key); err != nil {
		return err
	}
	base, listener, err := encapPlan(mode, port)
	if err != nil {
		return err
	}
	if base == "xgre" {
		base = "gre"
	}
	link, err := kernelLink(base, name, src, dst, local, peer, mtu)
	if err != nil {
		return err
	}
	setLinkID(link, key, port)
	if gre, ok := link.(*netlink.Gretun); ok && key != 0 {
		gre.IKey, gre.OKey = key, key
		// TOS 1 selects inheritance from the inner IP packet on Linux.
		if mode == "xgre" {
			gre.Ttl, gre.Tos, gre.PMtuDisc = 255, 1, 0
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if listener != nil {
		if port < 1024 || port > 65535 {
			return errors.New("invalid UDP port")
		}
		udpPort := uint16(port)
		switch l := link.(type) {
		case *netlink.Gretun:
			l.EncapType, l.EncapDport = netlink.FOU_ENCAP_DIRECT, udpPort
		case *netlink.Iptun:
			l.EncapType, l.EncapDport = netlink.FOU_ENCAP_GUE, udpPort
		default:
			return errors.New("incompatible UDP encapsulation")
		}
		if err := addUDPListener(*listener, udpPort); err != nil {
			return fmt.Errorf("create Linux %s listener: %w", mode, err)
		}
		defer func() { err = errors.Join(err, netlink.FouDel(*listener)) }()
	}
	remove, err := addLink(link)
	if err != nil {
		return fmt.Errorf("create %s link: %w", mode, err)
	}
	defer func() { err = errors.Join(err, remove()) }()
	if link.Attrs().Index <= 0 {
		return errors.New("kernel did not return interface index")
	}
	bits := local.BitLen()
	if mode == "isatap" {
		bits = 64 // the driver drops senders outside the prefix of its own address
	}
	if err := configureLink(link, local, peer, bits, mtu, Routes{}); err != nil {
		return err
	}
	ready()
	<-ctx.Done()
	return nil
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
