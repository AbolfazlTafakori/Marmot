package native

import (
	"context"
	"errors"
	"net/netip"
	"os/exec"
	"time"

	"marmot/internal/serviceprofile"
	"marmot/internal/shabdiz"
	"marmot/internal/tun"
)

func prepare(name string) (runner, error) {
	p, err := serviceprofile.Load(name)
	if err != nil {
		return nil, err
	}
	family := serviceprofile.Owner(name)
	if family == serviceprofile.OpenVPN && !serviceprofile.Fleet() {
		return nil, errors.New("OpenVPN requires the managed external unit")
	}
	if family == serviceprofile.Carrier && !embeddedCarrier {
		return nil, errors.New("build with scripts/embedded_xray.py to enable XHTTP and Vision")
	}
	return func(ctx context.Context, _ string, ready func()) error { return runProfile(ctx, name, p, ready) }, nil
}

func kernelRunner(name string, p serviceprofile.Profile) (runner, error) {
	if serviceprofile.Owner(name) != serviceprofile.Kernel || p.Validate(name) != nil {
		return nil, errors.New("invalid kernel profile")
	}
	return func(ctx context.Context, _ string, ready func()) error { return runProfile(ctx, name, p, ready) }, nil
}

func runProfile(ctx context.Context, name string, p serviceprofile.Profile, ready func()) error {
	p = ResolveMTU(ctx, name, p)
	switch serviceprofile.Owner(name) {
	case serviceprofile.OpenVPN:
		args, err := serviceprofile.VPNCommand(p, serviceprofile.Credentials(name))
		if err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, "/usr/sbin/openvpn", args[1:]...) //nolint:gosec // Fixed executable and typed, validated VPN options only.
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
		cmd.WaitDelay = time.Second
		if err := cmd.Start(); err != nil {
			return err
		}
		ready()
		err = cmd.Wait()
		if ctx.Err() != nil {
			return nil
		}
		return errors.Join(err, errors.New("OpenVPN exited"))
	case serviceprofile.Kernel:
		return tun.KernelReady(ctx, p.Mode, p.Device, netip.MustParseAddr(p.Source), netip.MustParseAddr(p.Addr), netip.MustParseAddr(p.Local), netip.MustParseAddr(p.Peer), p.MTU, p.KernelPort, p.GREKey, ready)
	case serviceprofile.Tunnel:
		dir := serviceprofile.Credentials(name)
		return RunTunnel(ctx, p, dir+"cert.pem", dir+"key.pem", dir+"peer.pem", ready)
	case serviceprofile.Carrier:
		return runCarrier(ctx, name, p, ready)
	case serviceprofile.Datagram:
		return shabdiz.Run(ctx, name, p, ready)
	case serviceprofile.AWG:
		return runAWG(ctx, name, p, ready)
	default:
		return errors.New("unsupported native link mode")
	}
}

func runAWG(ctx context.Context, name string, p serviceprofile.Profile, ready func()) error {
	d, err := OpenVPNLink(name, p)
	if err != nil {
		return err
	}
	defer d.Close()
	ready()
	select {
	case <-ctx.Done():
		return nil
	case <-d.Wait():
		return errors.New("AWG stopped unexpectedly")
	}
}
