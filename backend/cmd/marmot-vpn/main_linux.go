// Command marmot-vpn runs one validated, administrator-registered VPN link.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"

	"marmot/internal/native"
	"marmot/internal/serviceprofile"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 1 {
		return errors.New("expected one VPN service name")
	}
	name := args[0]
	p, err := serviceprofile.Load(name)
	if err != nil {
		return err
	}
	if _, err := net.InterfaceByName(p.Device); err == nil {
		return errors.New("interface already exists")
	}
	dir := serviceprofile.Credentials(name)
	switch p.Mode {
	case "awg":
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		defer stop()
		d, err := native.OpenAWG(name, p)
		if err != nil {
			return err
		}
		defer d.Close()
		select {
		case <-ctx.Done():
			return nil
		case <-d.Wait():
			return errors.New("AWG stopped unexpectedly")
		}
	case "openvpn-udp", "openvpn-tcp":
		return runOpenVPN(p, dir)
	default:
		return errors.New("not a VPN profile")
	}
}

func openVPNArgs(p serviceprofile.Profile, dir string) []string {
	a := netip.MustParseAddrPort(p.Addr)
	port := strconv.Itoa(int(a.Port()))
	family := "4"
	if a.Addr().Is6() {
		family = "6"
	}
	proto := "udp" + family
	if p.Mode == "openvpn-tcp" {
		proto = "tcp" + family + "-" + p.Role
	}
	peer := "server"
	if p.Role == "server" {
		peer = "client"
	}
	args := []string{"openvpn", "--dev", p.Device, "--dev-type", "tun", "--proto", proto,
		"--ifconfig", p.Local, p.Peer, "--tun-mtu", strconv.Itoa(p.MTU),
		"--tls-" + p.Role, "--tls-version-min", "1.2", "--ca", dir + "ca.pem", "--cert", dir + "cert.pem", "--key", dir + "key.pem",
		"--remote-cert-tls", peer, "--verify-x509-name", peer, "name", "--cipher", "AES-256-GCM",
		"--ping", "10", "--ping-restart", "60", "--auth-nocache"}
	if p.Role == "server" {
		return append(args, "--dh", "none", "--local", a.Addr().String(), "--lport", port)
	}
	if p.Source != "" {
		return append(args, "--local", p.Source, "--lport", "0", "--remote", a.Addr().String(), port)
	}
	return append(args, "--nobind", "--remote", a.Addr().String(), port)
}

func runOpenVPN(p serviceprofile.Profile, dir string) error {
	args := openVPNArgs(p, dir)
	if p.TLSCrypt {
		args = append(args, "--tls-crypt", dir+"tls-crypt.key")
	}
	routes, err := p.VPNRoutes()
	if err != nil {
		return err
	}
	for _, prefix := range routes.Remote() {
		mask := net.IP(net.CIDRMask(prefix.Bits(), 32))
		args = append(args, "--route", prefix.Addr().String(), mask.String(), p.Peer)
	}
	return unix.Exec("/usr/sbin/openvpn", args, []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"})
}
