// Package serviceprofile defines the editable, non-shell configuration
// shared by the panel and local service entry points.
package serviceprofile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"marmot/internal/tun"
)

// Profile configures one registered helper or point-to-point link.
type Profile struct {
	PSK        bool   `json:"psk,omitempty"`
	GREKey     uint32 `json:"greKey,omitempty"`
	KernelPort int    `json:"kernelPort,omitempty"`
	Keepalive  int    `json:"keepalive,omitempty"`
	TLSCrypt   bool   `json:"tlsCrypt,omitempty"`
	Mode       string `json:"mode"`
	Role       string `json:"role"`
	Addr       string `json:"addr"`
	Peer       string `json:"peer,omitempty"`
	Local      string `json:"local,omitempty"`
	MTU        int    `json:"mtu,omitempty"`
	Near       string `json:"near,omitempty"`
	Far        string `json:"far,omitempty"`
	Device     string `json:"device,omitempty"`
	ServerName string `json:"serverName,omitempty"`
	ID         string `json:"id,omitempty"`
	Path       string `json:"path,omitempty"`
	Source     string `json:"source,omitempty"`
}

// Managed reports whether the endpoint owns its address independently of peer pools.
func Managed(name string) bool { return name == "managed-tcp" || name == "managed-udp" }

// Name limits systemd instances to fixed families and safe file names.
var Name = regexp.MustCompile("^marmot-(carrier|tun|awg|openvpn|kernel|shabdiz)@[A-Za-z0-9][A-Za-z0-9_-]{0,47}$")

// Directory is the single writable managed profile location.
const Directory = "/var/lib/marmot/profiles"

// Limit bounds one serialized profile in bytes.
const Limit = 16384

// Load reads the persisted profile for a registered instance.
func Load(name string) (Profile, error) {
	if !Name.MatchString(name) {
		return Profile{}, errors.New("invalid unit")
	}
	f, err := os.OpenInRoot(Directory, name+".json")
	if err != nil {
		return Profile{}, err
	}
	defer func() { _ = f.Close() }()
	return Read(name, f)
}

// Read validates a single, size-limited JSON object.
func Read(name string, r io.Reader) (Profile, error) {
	var p Profile
	lr := &io.LimitedReader{R: r, N: Limit + 1}
	d := json.NewDecoder(lr)
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || lr.N == 0 {
		return Profile{}, errors.New("invalid profile")
	}
	return p, p.Validate(name)
}

func endpoint(s string) (netip.AddrPort, bool) {
	a, err := netip.ParseAddrPort(s)
	return a, err == nil && a.Port() != 0 && a.Addr().Zone() == "" && !a.Addr().Is4In6() && !a.Addr().IsMulticast()
}

// Validate checks the role, mode and endpoint constraints before saving.
func (p Profile) Validate(name string) error {
	if !Name.MatchString(name) || (p.Role != "client" && p.Role != "server") {
		return errors.New("invalid unit or role")
	}
	if strings.HasPrefix(name, "marmot-kernel@") {
		return p.validateKernel()
	}
	if p.GREKey != 0 || p.KernelPort != 0 {
		return errors.New("unexpected kernel options")
	}
	addr, ok := endpoint(p.Addr)
	if !ok {
		return errors.New("invalid listen address")
	}
	if strings.HasPrefix(name, "marmot-awg@") || strings.HasPrefix(name, "marmot-openvpn@") {
		return p.validateVPN(name, addr)
	}
	if p.Keepalive != 0 || p.TLSCrypt || p.PSK {
		return errors.New("unexpected VPN options")
	}
	if strings.HasPrefix(name, "marmot-shabdiz@") {
		local, ok := endpoint(p.Peer)
		if !ok || !local.Addr().IsLoopback() || p.Mode != "shabdiz-udp" && p.Mode != "shabdiz-tcp" || p.Local != "" || p.Device != "" || p.MTU != 0 || p.ID != "" || p.Path != "" || p.Source != "" || p.Near != "" || p.Far != "" || p.ServerName != "" {
			return errors.New("expected a loopback UDP service and Shabdiz UDP or TCP")
		}
		if p.Role == "client" && !addr.Addr().IsGlobalUnicast() || p.Role == "server" && p.Mode == "shabdiz-udp" && addr.Port() == local.Port() {
			return errors.New("invalid or conflicting endpoint")
		}
		return nil
	}
	if strings.HasPrefix(name, "marmot-tun@") {
		if p.Source != "" || p.Path != "" || p.ID != "" || p.ServerName != "" {
			return errors.New("unexpected carrier fields")
		}
		switch p.Mode {
		case "tun":
			if !addr.Addr().IsLoopback() {
				return errors.New("TUN requires loopback")
			}
		case "direct-masque", "direct-tls":
			if p.Role == "client" && !addr.Addr().IsGlobalUnicast() {
				return errors.New("invalid direct endpoint")
			}
			inner, _ := netip.ParseAddr(p.Local)
			if p.Mode == "direct-masque" && (p.MTU > 1500 || inner.Is4() && p.MTU > 1150) {
				return errors.New("direct MASQUE MTU must be 576..1150 for IPv4 or 1280..1500 for IPv6")
			}
		default:
			return errors.New("unsupported TUN mode")
		}
		a, _ := netip.ParseAddr(p.Local)
		b, _ := netip.ParseAddr(p.Peer)
		if err := tun.Validate(p.Device, a, b, p.MTU); err != nil {
			return err
		}
		routes, err := tun.ParseRoutes(a, b, p.Near, p.Far)
		if err != nil {
			return err
		}
		if addr.Addr() == a || addr.Addr() == b {
			return errors.New("underlay overlaps link")
		}
		for _, prefix := range routes.Remote() {
			if prefix.Contains(addr.Addr()) {
				return errors.New("underlay inside remote subnet")
			}
		}
		return nil
	}
	if p.Local != "" || p.Near != "" || p.Far != "" || p.Device != "" || p.MTU != 0 {
		return errors.New("unexpected TUN fields")
	}
	id, err := uuid.Parse(p.ID)
	if err != nil || id == uuid.Nil || id.String() != p.ID {
		return errors.New("canonical nonzero UUID required")
	}
	if p.ServerName == "" || strings.ContainsAny(p.ServerName, " /?#@\r\n\t") {
		return errors.New("invalid TLS name")
	}
	switch p.Mode {
	case "xhttp":
		if len(p.Path) < 2 || p.Path[0] != '/' || strings.ContainsAny(p.Path, "?# \\%\t\r\n") || strings.Contains(p.Path, "..") {
			return errors.New("invalid XHTTP path")
		}
	case "vision":
		if p.Path != "" {
			return errors.New("unexpected path")
		}
	default:
		return errors.New("unsupported carrier")
	}
	peer, ok := endpoint(p.Peer)
	if !ok || peer == addr || peer.Addr().IsUnspecified() {
		return errors.New("invalid peer endpoint")
	}
	if p.Role == "server" {
		if !peer.Addr().IsLoopback() || addr.Port() == peer.Port() || p.Source != "" {
			return errors.New("need separate loopback backend")
		}
	} else {
		if !addr.Addr().IsLoopback() {
			return errors.New("need loopback listener")
		}
		if p.Source != "" {
			src, err := netip.ParseAddr(p.Source)
			if err != nil || src.Zone() != "" || src.Is4In6() || src.IsUnspecified() || src.IsMulticast() || src.BitLen() != peer.Addr().BitLen() {
				return errors.New("invalid source")
			}
		}
	}
	return nil
}

// Credentials returns the administrator-provisioned certificate directory.
func Credentials(name string) string { return fmt.Sprintf("/etc/marmot/credentials/%s/", name) }

func (p Profile) validateKernel() error {
	if p.ID != "" || p.Path != "" || p.ServerName != "" || p.Near != "" || p.Far != "" || p.TLSCrypt || p.PSK || p.Keepalive != 0 {
		return errors.New("unexpected kernel fields")
	}
	src, _ := netip.ParseAddr(p.Source)
	dst, _ := netip.ParseAddr(p.Addr)
	local, _ := netip.ParseAddr(p.Local)
	peer, _ := netip.ParseAddr(p.Peer)
	return tun.ValidateKernel(p.Mode, p.Device, src, dst, local, peer, p.MTU, p.KernelPort, p.GREKey)
}
