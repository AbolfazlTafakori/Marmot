// Command marmot-vpn runs one validated, administrator-registered VPN link.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"

	"os"
	"os/signal"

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
	p = native.ResolveMTU(context.Background(), name, p)
	dir := serviceprofile.Credentials(name)
	switch p.Mode {
	case "awg", "wireguard":
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		defer stop()
		d, err := native.OpenVPNLink(name, p)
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
	return serviceprofile.OpenVPNArgs(p, dir)
}
func runOpenVPN(p serviceprofile.Profile, dir string) error {
	args, err := serviceprofile.VPNCommand(p, dir)
	if err != nil {
		return err
	}
	return unix.Exec("/usr/sbin/openvpn", args, []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"})
}
