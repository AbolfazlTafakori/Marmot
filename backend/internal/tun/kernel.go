package tun

import (
	"errors"
	"net/netip"
)

func validateEndpoints(name string, src, dst, local, peer netip.Addr, mtu int) error {
	if err := Validate(name, local, peer, mtu); err != nil {
		return err
	}
	if !src.IsGlobalUnicast() || !dst.IsGlobalUnicast() || src.Is4In6() || dst.Is4In6() || src.Zone() != "" || dst.Zone() != "" || src.BitLen() != dst.BitLen() || src == dst || src == local || src == peer || dst == local || dst == peer {
		return errors.New("need distinct unicast underlay endpoints, separate from link addresses")
	}

	return nil
}

// ValidateKernel checks the same family, key and port rules on the panel and Linux.
func ValidateKernel(mode, name string, src, dst, local, peer netip.Addr, mtu, port int, key uint32) error {
	if err := validateEndpoints(name, src, dst, local, peer, mtu); err != nil {
		return err
	}
	if mode == "xgre" && key == 0 || mode == "fou-gre" && key > 0xffffff || key != 0 && mode != "xgre" && mode != "fou-gre" {
		return errors.New("xgre needs a 32-bit key, fou-gre allows an optional 24-bit key")
	}
	if mode == "fou-gre" || mode == "gue-ipip" {
		if port < 1024 || port > 65535 {
			return errors.New("kernel port must be 1024..65535")
		}
	} else if port != 0 {
		return errors.New("unexpected kernel port")
	}
	switch mode {
	case "gre", "xgre", "fou-gre":
		if src.Is4() {
			return nil
		}
	case "ip6gre":
		if src.Is6() {
			return nil
		}
	case "ipip", "gue-ipip":
		if src.Is4() && local.Is4() {
			return nil
		}
	case "sit":
		if src.Is4() && local.Is6() {
			return nil
		}
	}
	return errors.New("unsupported kernel link or address family")
}
