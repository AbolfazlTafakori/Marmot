package native

import (
	"context"
	"errors"
	"net/netip"
	"strings"

	"marmot/internal/serviceprofile"
	"marmot/internal/shabdiz"
	"marmot/internal/tun"
)

func run(ctx context.Context, name string, ready func()) error {
	p, err := serviceprofile.Load(name)
	if err != nil {
		return err
	}
	if strings.HasPrefix(name, "marmot-kernel@") {
		return tun.KernelReady(ctx, p.Mode, p.Device, netip.MustParseAddr(p.Source), netip.MustParseAddr(p.Addr), netip.MustParseAddr(p.Local), netip.MustParseAddr(p.Peer), p.MTU, p.KernelPort, p.GREKey, ready)
	}
	if strings.HasPrefix(name, "marmot-tun@") {
		dir := serviceprofile.Credentials(name)
		return RunTunnel(ctx, p, dir+"cert.pem", dir+"key.pem", dir+"peer.pem", ready)
	}
	if strings.HasPrefix(name, "marmot-carrier@") {
		return runCarrier(ctx, name, p, ready)
	}
	if strings.HasPrefix(name, "marmot-shabdiz@") {
		return shabdiz.Run(ctx, name, p, ready)
	}
	if p.Mode != "awg" {
		return errors.New("unsupported native link mode")
	}
	d, err := OpenAWG(name, p)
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
