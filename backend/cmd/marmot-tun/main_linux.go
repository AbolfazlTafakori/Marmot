// Command marmot-tun connects a point-to-point Linux TUN to a local
// TCP port mapping. The end nodes pin one another's public certificates.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"marmot/internal/native"
	"marmot/internal/serviceprofile"
	"marmot/internal/tun"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	name := flag.String("name", "", "exclusive Linux TUN name")
	local := flag.String("local", "", "local private IP")
	remote := flag.String("peer", "", "peer private IP")
	addr := flag.String("addr", "", "loopback Marmot TCP mapping or local backend address")
	listen := flag.Bool("listen", false, "serve the local backend")
	mtu := flag.Int("mtu", 1400, "packet size")
	cert := flag.String("cert", "", "own certificate PEM")
	key := flag.String("key", "", "own key PEM")
	pin := flag.String("peer-cert", "", "peer public leaf PEM")
	near := flag.String("local-nets", "", "comma-separated private local prefixes")
	far := flag.String("remote-nets", "", "comma-separated private peer prefixes")
	mode := flag.String("kernel", "", "link without TLS, encrypted only by ipsec: "+strings.Join(serviceprofile.KernelModes(), ", "))
	keyID := flag.Uint64("gre-key", 0, "link identifier: GRE key, VXLAN or GENEVE VNI, ERSPAN or L2TPv3 session, EoIP tunnel ID")
	secret := flag.String("secret", "", "file with the 32-byte base64 secret of an ipsec link")
	port := flag.Int("kernel-port", 0, "shared UDP port for FOU, GUE, VXLAN, GENEVE, L2TPv3, bareudp and the key exchange of ipsec (1024..65535)")
	outer := flag.String("outer-local", "", "local underlay address")
	target := flag.String("outer-peer", "", "remote underlay address")
	managed := flag.String("profile", "", "registered TUN service name")
	flag.Parse()
	direct := ""
	if *managed != "" {
		if flag.NFlag() != 1 {
			return errors.New("profile cannot be mixed with CLI settings")
		}
		p, err := serviceprofile.Load(*managed)
		if err != nil {
			return err
		}
		if strings.HasPrefix(*managed, "marmot-kernel@") {
			if flag.NArg() != 0 {
				return errors.New("unexpected positional argument")
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			p = native.ResolveMTU(ctx, *managed, p)
			return native.RunKernel(ctx, *managed, p, func() {})
		}
		if p.Mode == "direct-tls" || p.Mode == "direct-masque" {
			direct = p.Mode
		} else if p.Mode != "tun" {
			return errors.New("expected TUN profile")
		}
		dir := serviceprofile.Credentials(*managed)
		*name, *local, *remote, *addr, *mtu, *listen = p.Device, p.Local, p.Peer, p.Addr, p.MTU, p.Role == "server"
		*near, *far = p.Near, p.Far
		*cert, *key, *pin = dir+"cert.pem", dir+"key.pem", dir+"peer.pem"
	}
	if flag.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	a, err := netip.ParseAddr(*local)
	if err != nil {
		return err
	}
	b, err := netip.ParseAddr(*remote)
	if err != nil {
		return err
	}
	if *mode == "" { // a kernel link has rules of its own
		if err := tun.Validate(*name, a, b, *mtu); err != nil {
			return err
		}
	}
	_, err = tun.ParseRoutes(a, b, *near, *far)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *mode != "" {
		if *addr != "" || *cert != "" || *key != "" || *pin != "" || *listen || *near != "" || *far != "" {
			return errors.New("kernel links are point-to-point only and cannot use TCP or TLS flags")
		}
		src, err := netip.ParseAddr(*outer)
		if err != nil {
			return err
		}
		dst, err := netip.ParseAddr(*target)
		if err != nil {
			return err
		}
		if *keyID > 0xffffffff {
			return errors.New("GRE key exceeds 32 bits")
		}
		link := tun.Link{Mode: *mode, Name: *name, Src: src, Dst: dst, Local: a, Peer: b, MTU: *mtu, Port: *port, Key: uint32(*keyID), Client: src.Less(dst)}
		if tun.KernelSecret(*mode) {
			if link.Secret, err = native.ReadSecret(*secret); err != nil {
				return err
			}
		}
		return link.Run(ctx, func() {})
	}
	if *keyID != 0 || *port != 0 || *outer != "" || *target != "" {
		return errors.New("underlay flags require -kernel")
	}
	if direct == "" {
		direct = "tun"
	}
	role := "client"
	if *listen {
		role = "server"
	}
	profile := serviceprofile.Profile{Device: *name, Mode: direct, Role: role, Local: *local, Peer: *remote, Addr: *addr, MTU: *mtu, Near: *near, Far: *far}
	return native.RunTunnel(ctx, profile, *cert, *key, *pin, func() {})
}
