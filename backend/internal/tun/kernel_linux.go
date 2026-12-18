package tun

import (
	"context"
	"errors"
	"net/netip"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

func kernelLink(mode, name string, src, dst, local, peer netip.Addr, mtu int) (netlink.Link, error) {
	if err := Validate(name, local, peer, mtu); err != nil {
		return nil, err
	}
	if !src.IsGlobalUnicast() || !dst.IsGlobalUnicast() || src.Is4In6() || dst.Is4In6() || src.Zone() != "" || dst.Zone() != "" || src.BitLen() != dst.BitLen() || src == dst || src == local || src == peer || dst == local || dst == peer {
		return nil, errors.New("need distinct unicast underlay endpoints, separate from link addresses")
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
	return nil, errors.New("unsupported kernel mode or mismatched address families")
}

// Kernel owns an unencrypted Linux point-to-point link until cancellation.
// LinkAdd is exclusive. Never replace or delete a pre-existing interface.
func Kernel(ctx context.Context, mode, name string, src, dst, local, peer netip.Addr, mtu int) (err error) {
	link, err := kernelLink(mode, name, src, dst, local, peer, mtu)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := netlink.LinkAdd(link); err != nil {
		return err
	}
	if link.Attrs().Index <= 0 {
		return errors.New("kernel did not return interface index")
	}
	defer func() { err = errors.Join(err, netlink.LinkDel(link)) }()
	if err := configure(link, local, peer, mtu, Routes{}); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}
