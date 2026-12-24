// Package native owns in-process link engines shared by the daemon and CLI.
package native

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	awgtun "github.com/amnezia-vpn/amneziawg-go/v3/tun"
	"github.com/vishvananda/netlink"

	"marmot/internal/serviceprofile"
	"marmot/internal/tun"
)

func appendKey(dst *bytes.Buffer, dir *os.Root, field, file string) error {
	f, err := dir.Open(file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, 47))
	defer clear(data)
	if err != nil || len(data) > 46 {
		return errors.New("invalid AWG credential")
	}
	data = bytes.TrimSuffix(bytes.TrimSuffix(data, []byte("\n")), []byte("\r"))
	var key [33]byte
	defer clear(key[:])
	if len(data) != 44 {
		return errors.New("expected a base64 AWG key")
	}
	n, err := base64.StdEncoding.Strict().Decode(key[:], data)
	if err != nil || n != 32 || [32]byte(key[:32]) == [32]byte{} {
		return errors.New("invalid AWG key")
	}
	dst.WriteString(field + "=")
	dst.Write(hex.AppendEncode(dst.AvailableBuffer(), key[:32]))
	dst.WriteByte('\n')
	return nil
}

// writeConfig feeds the library directly. No control socket or command line
// is created and no raw library error containing key material is logged.
func writeConfig(dst *bytes.Buffer, p serviceprofile.Profile, dir *os.Root, routes tun.Routes) error {
	dst.Grow(512 + len(routes.Remote())*64)
	if err := appendKey(dst, dir, "private_key", "private.key"); err != nil {
		return err
	}
	if p.Role == "server" {
		fmt.Fprintf(dst, "listen_port=%d\n", netip.MustParseAddrPort(p.Addr).Port())
	}
	if p.Obfuscation != "" {
		writeObfuscation(dst, p.Obfuscation)
	}
	if err := appendKey(dst, dir, "public_key", "peer.pub"); err != nil {
		return err
	}
	if p.PSK {
		if err := appendKey(dst, dir, "preshared_key", "preshared.key"); err != nil {
			return err
		}
	}
	peer := netip.MustParseAddr(p.Peer)
	fmt.Fprintf(dst, "allowed_ip=%s\n", netip.PrefixFrom(peer, peer.BitLen()))
	for _, prefix := range routes.Remote() {
		fmt.Fprintf(dst, "allowed_ip=%s\n", prefix)
	}
	if p.Role == "client" {
		interval := p.Keepalive
		if interval == 0 {
			interval = 25
		}
		fmt.Fprintf(dst, "endpoint=%s\npersistent_keepalive_interval=%d\n", p.Addr, interval)
	}
	return nil
}

// writeObfuscation derives AmneziaWG's parameters from the shared word. The
// two ends must agree on all of them but the junk packets.
func writeObfuscation(dst *bytes.Buffer, word string) {
	h := sha256.Sum256([]byte("marmot-awg " + word))
	s1, s2 := 15+int(h[0])%64, 15+int(h[1])%64
	if s1+56 == s2 { // would make the padded handshake messages equally long
		s2++
	}
	fmt.Fprintf(dst, "jc=%d\njmin=%d\njmax=%d\ns1=%d\ns2=%d\n", 3+int(h[2])%6, 40, 40+int(h[3])%64+30, s1, s2)
	for i := range uint32(4) {
		// One quarter of the range each keeps the four distinct, and
		// clear of WireGuard's own 1 to 4.
		v := binary.BigEndian.Uint32(h[4+4*i:])%(1<<30-8) + 8 + i<<30
		fmt.Fprintf(dst, "h%d=%d\n", i+1, v)
	}
}

// OpenAWG returns an active, exclusively owned link. Close removes its routes.
func OpenAWG(name string, p serviceprofile.Profile) (*device.Device, error) {
	if serviceprofile.FamilyFor(p.Mode) != serviceprofile.AWG || p.Validate(name) != nil {
		return nil, errors.New("invalid AWG profile")
	}
	dir, err := os.OpenRoot(serviceprofile.Credentials(name))
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	routes, err := p.VPNRoutes()
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	defer func() { clear(buf.Bytes()) }()
	if err := writeConfig(&buf, p, dir, routes); err != nil {
		return nil, err
	}
	f, err := tun.CreateExclusive(p.Device, true)
	if err != nil {
		return nil, err
	}
	iface, err := awgtun.CreateTUNFromFile(f, p.MTU)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	d := device.NewDevice(iface, conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	ok := false
	defer func() {
		if !ok {
			d.Close()
		}
	}()
	if d.IpcSetOperation(bytes.NewReader(buf.Bytes())) != nil {
		return nil, errors.New("AWG configuration rejected")
	}
	if err := d.Up(); err != nil {
		return nil, err
	}
	link, err := netlink.LinkByName(p.Device)
	if err != nil {
		return nil, err
	}
	if err := tun.ConfigureLink(link, netip.MustParseAddr(p.Local), netip.MustParseAddr(p.Peer), p.MTU, routes); err != nil {
		return nil, err
	}
	ok = true
	return d, nil
}
