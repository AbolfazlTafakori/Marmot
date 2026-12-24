package native

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"os"
	"strings"

	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netlink/nl"
	"golang.org/x/sys/unix"

	"marmot/internal/serviceprofile"
	"marmot/internal/tun"
)

// VPNLink is a running WireGuard or AmneziaWG link.
type VPNLink interface {
	Close()
	Wait() chan struct{}
}

// OpenVPNLink opens the link of a marmot-awg profile. Plain WireGuard uses
// the kernel's implementation, which is much faster, and falls back to the
// embedded engine on kernels without it.
func OpenVPNLink(name string, p serviceprofile.Profile) (VPNLink, error) {
	if p.Mode == "wireguard" {
		l, err := openWireGuard(name, p)
		if err == nil {
			return l, nil
		}
		if !errors.Is(err, unix.EOPNOTSUPP) && !errors.Is(err, unix.ENOENT) {
			return nil, err
		}
	}
	d, err := OpenAWG(name, p)
	if err != nil {
		return nil, err
	}
	return d, nil
}

type kernelWireGuard struct {
	link netlink.Link
	done chan struct{}
}

func (k *kernelWireGuard) Close()              { _ = netlink.LinkDel(k.link) }
func (k *kernelWireGuard) Wait() chan struct{} { return k.done }

// linux/wireguard.h
const (
	wgSetDevice     = 1
	wgIfName        = 2
	wgPrivateKey    = 3
	wgFlags         = 5
	wgListenPort    = 6
	wgPeers         = 8
	wgReplacePeers  = 1
	wgPeerKey       = 1
	wgPeerPSK       = 2
	wgPeerEndpoint  = 4
	wgPeerKeepalive = 5
	wgPeerAllowed   = 9
	wgIPFamily      = 1
	wgIPAddr        = 2
	wgIPMask        = 3
)

func openWireGuard(name string, p serviceprofile.Profile) (VPNLink, error) {
	if p.Mode != "wireguard" || p.Validate(name) != nil {
		return nil, errors.New("invalid WireGuard profile")
	}
	routes, err := p.VPNRoutes()
	if err != nil {
		return nil, err
	}
	dir, err := os.OpenRoot(serviceprofile.Credentials(name))
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	family, err := netlink.GenlFamilyGet("wireguard")
	if err != nil {
		return nil, unix.EOPNOTSUPP
	}
	attrs := netlink.NewLinkAttrs()
	attrs.Name = p.Device
	link := &netlink.Wireguard{LinkAttrs: attrs}
	if err := netlink.LinkAdd(link); err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = netlink.LinkDel(link)
		}
	}()
	config, err := wireGuardConfig(p, dir, routes)
	if err != nil {
		return nil, err
	}
	req := nl.NewNetlinkRequest(int(family.ID), unix.NLM_F_ACK)
	req.AddData(&nl.Genlmsg{Command: wgSetDevice, Version: 1})
	for _, a := range config {
		req.AddData(a)
	}
	if _, err := req.Execute(unix.NETLINK_GENERIC, 0); err != nil {
		return nil, errors.New("the kernel rejected the WireGuard configuration")
	}
	if err := tun.ConfigureLink(link, netip.MustParseAddr(p.Local), netip.MustParseAddr(p.Peer), p.MTU, routes); err != nil {
		return nil, err
	}
	ok = true
	return &kernelWireGuard{link: link, done: make(chan struct{})}, nil
}

func wireGuardConfig(p serviceprofile.Profile, dir *os.Root, routes tun.Routes) ([]*nl.RtAttr, error) {
	private, err := readKey(dir, "private.key")
	if err != nil {
		return nil, err
	}
	public, err := readKey(dir, "peer.pub")
	if err != nil {
		return nil, err
	}
	out := []*nl.RtAttr{nl.NewRtAttr(wgIfName, nl.ZeroTerminated(p.Device)), nl.NewRtAttr(wgPrivateKey, private),
		nl.NewRtAttr(wgFlags, nl.Uint32Attr(wgReplacePeers))}
	peers := nl.NewRtAttr(unix.NLA_F_NESTED|wgPeers, nil)
	peer := peers.AddRtAttr(unix.NLA_F_NESTED, nil)
	peer.AddRtAttr(wgPeerKey, public)
	if p.PSK {
		psk, err := readKey(dir, "preshared.key")
		if err != nil {
			return nil, err
		}
		peer.AddRtAttr(wgPeerPSK, psk)
	}
	addr := netip.MustParseAddrPort(p.Addr)
	if p.Role == "server" {
		out = append(out, nl.NewRtAttr(wgListenPort, nl.Uint16Attr(addr.Port())))
	} else {
		peer.AddRtAttr(wgPeerEndpoint, sockaddr(addr))
		interval := p.Keepalive
		if interval == 0 {
			interval = 25
		}
		peer.AddRtAttr(wgPeerKeepalive, nl.Uint16Attr(uint16(interval))) //nolint:gosec // validated range
	}
	allowed := peer.AddRtAttr(unix.NLA_F_NESTED|wgPeerAllowed, nil)
	far := netip.MustParseAddr(p.Peer)
	for _, prefix := range append([]netip.Prefix{netip.PrefixFrom(far, far.BitLen())}, routes.Remote()...) {
		ip := allowed.AddRtAttr(unix.NLA_F_NESTED, nil)
		family := uint16(unix.AF_INET)
		if prefix.Addr().Is6() {
			family = unix.AF_INET6
		}
		ip.AddRtAttr(wgIPFamily, nl.Uint16Attr(family))
		ip.AddRtAttr(wgIPAddr, prefix.Addr().AsSlice())
		ip.AddRtAttr(wgIPMask, nl.Uint8Attr(uint8(prefix.Bits()))) //nolint:gosec // at most 128
	}
	return append(out, peers), nil
}

// sockaddr encodes a struct sockaddr_in or sockaddr_in6.
func sockaddr(a netip.AddrPort) []byte {
	if a.Addr().Is4() {
		b := binary.BigEndian.AppendUint16(nl.Uint16Attr(unix.AF_INET), a.Port())
		return append(append(b, a.Addr().AsSlice()...), make([]byte, 8)...)
	}
	b := binary.BigEndian.AppendUint16(nl.Uint16Attr(unix.AF_INET6), a.Port())
	b = append(append(b, 0, 0, 0, 0), a.Addr().AsSlice()...)
	return append(b, 0, 0, 0, 0)
}

func readKey(dir *os.Root, file string) ([]byte, error) {
	f, err := dir.Open(file)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, 47))
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.Strict().DecodeString(strings.TrimRight(string(raw), "\r\n"))
	if err != nil || len(key) != 32 || [32]byte(key) == [32]byte{} {
		return nil, errors.New("invalid WireGuard key")
	}
	return key, nil
}
