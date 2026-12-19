// Command marmot-tun connects a point-to-point Linux TUN to a local
// TCP port mapping. The end nodes pin one another's public certificates.
package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"marmot/internal/serviceprofile"
	"marmot/internal/transport/masque"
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
	mode := flag.String("kernel", "", "unencrypted kernel link on trusted underlay: gre, xgre, ip6gre, ipip, sit, fou-gre, gue-ipip")
	keyID := flag.Uint64("gre-key", 0, "32-bit xgre ID or optional 24-bit fou-gre ID")
	port := flag.Int("kernel-port", 0, "shared UDP port for FOU/GUE (1024..65535)")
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
			return tun.KernelKeyed(ctx, p.Mode, p.Device, netip.MustParseAddr(p.Source), netip.MustParseAddr(p.Addr), netip.MustParseAddr(p.Local), netip.MustParseAddr(p.Peer), p.MTU, p.KernelPort, p.GREKey)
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
	if err := tun.Validate(*name, a, b, *mtu); err != nil {
		return err
	}
	routes, err := tun.ParseRoutes(a, b, *near, *far)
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
		return tun.KernelKeyed(ctx, *mode, *name, src, dst, a, b, *mtu, *port, uint32(*keyID))
	}
	if *keyID != 0 || *port != 0 || *outer != "" || *target != "" {
		return errors.New("underlay flags require -kernel")
	}
	ep, err := netip.ParseAddrPort(*addr)
	if err != nil || (direct == "" && !ep.Addr().IsLoopback()) || ep.Port() == 0 {
		return errors.New("need loopback host and nonzero port")
	}
	cfg, err := credentials(*cert, *key, *pin)
	if err != nil {
		return err
	}
	if direct == "direct-masque" {
		var link tun.PacketLink
		if *listen {
			l, e := masque.ListenTLS(ctx, ep, cfg)
			if e != nil {
				return e
			}
			defer func() { _ = l.Close() }()
			cancel := context.AfterFunc(ctx, func() { _ = l.Close() })
			defer cancel()
			c, e := l.Accept()
			if e != nil {
				return e
			}
			link = c.(tun.PacketLink)
		} else {
			c, e := masque.DialTLS(ctx, ep, netip.Addr{}, cfg, ep.Addr().String())
			if e != nil {
				return e
			}
			link = c.(tun.PacketLink)
		}
		dev, e := tun.OpenRoutes(*name, a, b, *mtu, routes)
		if e != nil {
			_ = link.Close()
			return e
		}
		return tun.BridgePackets(ctx, dev, link, a, b, *mtu, routes)
	}
	var ln net.Listener
	if *listen {
		var lc net.ListenConfig
		ln, err = lc.Listen(ctx, "tcp", ep.String())
		if err != nil {
			return err
		}
		defer func() { _ = ln.Close() }()
		cancel := context.AfterFunc(ctx, func() { _ = ln.Close() })
		defer cancel()
	}
	for ctx.Err() == nil {
		var raw net.Conn
		if *listen {
			raw, err = ln.Accept()
		} else {
			d := net.Dialer{Timeout: 5 * time.Second}
			raw, err = d.DialContext(ctx, "tcp", ep.String())
		}
		if err == nil {
			link := tls.Client(raw, cfg)
			if *listen {
				link = tls.Server(raw, cfg)
			}
			deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
			err = link.HandshakeContext(deadline)
			cancel()
			if err == nil {
				dev, openErr := tun.OpenRoutes(*name, a, b, *mtu, routes)
				if openErr != nil {
					_ = link.Close()
					return openErr
				}
				err = tun.BridgeRoutes(ctx, dev, link, a, b, *mtu, routes)
			} else {
				_ = raw.Close()
			}
		}
		if ctx.Err() != nil {
			break
		}
		fmt.Fprintln(os.Stderr, "link down", err)
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	return nil
}

func credentials(cert, key, pin string) (*tls.Config, error) {
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(pin)
	if err != nil {
		return nil, err
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("expected one peer certificate")
	}
	peer, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	if bytes.Equal(pair.Certificate[0], peer.Raw) {
		return nil, errors.New("distinct peer certificate required")
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAnyClientCert,
		InsecureSkipVerify: true, //nolint:gosec // Exact leaf pin and validity checked in VerifyConnection for both roles.
		VerifyConnection: func(cs tls.ConnectionState) error {
			now := time.Now()
			if len(cs.PeerCertificates) == 0 || !bytes.Equal(cs.PeerCertificates[0].Raw, peer.Raw) || now.Before(peer.NotBefore) || now.After(peer.NotAfter) {
				return errors.New("unexpected or expired peer certificate")
			}
			return nil
		}}, nil
}
