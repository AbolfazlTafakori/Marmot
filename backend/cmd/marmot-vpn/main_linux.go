// Command marmot-vpn runs one validated, administrator-registered VPN link.
package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"

	"marmot/internal/serviceprofile"
	"marmot/internal/tun"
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
		return runAWG(ctx, p, dir)
	case "openvpn-udp", "openvpn-tcp":
		return runOpenVPN(p, dir)
	default:
		return errors.New("not a VPN profile")
	}
}

func awgArgs(p serviceprofile.Profile, dir string, key string) ([]string, error) {
	raw, err := base64.StdEncoding.Strict().DecodeString(key)
	if err != nil || len(raw) != 32 || base64.StdEncoding.EncodeToString(raw) != key || [32]byte(raw) == [32]byte{} {
		return nil, errors.New("invalid peer public key")
	}
	addr := netip.MustParseAddrPort(p.Addr)
	peer := netip.MustParseAddr(p.Peer)
	args := []string{"set", p.Device, "private-key", dir + "private.key"}
	if p.Role == "server" {
		args = append(args, "listen-port", strconv.Itoa(int(addr.Port())))
	}
	allowed := []string{netip.PrefixFrom(peer, peer.BitLen()).String()}
	routes, err := p.VPNRoutes()
	if err != nil {
		return nil, err
	}
	for _, prefix := range routes.Remote() {
		allowed = append(allowed, prefix.String())
	}
	args = append(args, "peer", key)
	if p.PSK {
		args = append(args, "preshared-key", dir+"preshared.key")
	}
	args = append(args, "allowed-ips", strings.Join(allowed, ","))
	if p.Role == "client" {
		interval := p.Keepalive
		if interval == 0 {
			interval = 25
		}
		args = append(args, "endpoint", addr.String(), "persistent-keepalive", strconv.Itoa(interval))
	}
	return args, nil
}

func runAWG(ctx context.Context, p serviceprofile.Profile, dir string) error {
	key, err := os.ReadFile(dir + "peer.pub") //nolint:gosec // Fixed root and serviceprofile.Name-validated instance.
	if err != nil {
		return err
	}
	args, err := awgArgs(p, dir, strings.TrimSpace(string(key)))
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "/usr/local/bin/amneziawg-go", "-f", p.Device) //nolint:gosec // Fixed executable and validated interface.
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Stderr = os.Stderr
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 3 * time.Second
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait(); close(exited) }()
	defer func() {
		select {
		case <-exited: //nolint:errcheck // Already returning setup failure.
			return
		default:
			_ = cmd.Process.Kill()
			<-exited //nolint:errcheck // Reap after forced shutdown.
		}
	}()
	timeout := time.NewTimer(8 * time.Second)
	defer timeout.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-exited:
			return errors.Join(errors.New("AWG exited before setup"), err)
		case <-timeout.C:
			return errors.New("AWG control socket unavailable")
		case <-tick.C:
			if _, err := os.Stat("/run/amneziawg/" + p.Device + ".sock"); err != nil {
				continue
			}
			setup, cancel := context.WithTimeout(ctx, 4*time.Second)
			err := exec.CommandContext(setup, "/usr/bin/awg", args...).Run() //nolint:gosec // Fixed executable and typed arguments.
			cancel()
			if err != nil {
				return fmt.Errorf("AWG peer setup: %w", err)
			}
			link, err := netlink.LinkByName(p.Device)
			if err != nil {
				return err
			}
			routes, err := p.VPNRoutes()
			if err != nil {
				return err
			}
			if err := tun.ConfigureLink(link, netip.MustParseAddr(p.Local), netip.MustParseAddr(p.Peer), p.MTU, routes); err != nil {
				return err
			}
			err = <-exited
			if ctx.Err() != nil {
				return nil
			}
			return errors.Join(errors.New("AWG stopped unexpectedly"), err)
		}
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
