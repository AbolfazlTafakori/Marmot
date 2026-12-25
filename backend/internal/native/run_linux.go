package native

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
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

func kernelRunner(dir, name string, p serviceprofile.Profile) (runner, error) {
	if serviceprofile.Owner(name) != serviceprofile.Kernel || p.Validate(name) != nil {
		return nil, errors.New("invalid kernel profile")
	}
	var secret []byte
	if tun.KernelSecret(p.Mode) { // read now: the generation may be gone at a restart
		var err error
		if secret, err = linkSecret(filepath.Join(dir, "fleet", name)); err != nil {
			return nil, err
		}
	}
	return func(ctx context.Context, _ string, ready func()) error {
		link := ResolveMTU(ctx, name, p).KernelLink()
		link.Secret = secret
		return link.Run(ctx, ready)
	}, nil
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
		return RunKernel(ctx, name, p, ready)
	case serviceprofile.Tunnel:
		dir := serviceprofile.Credentials(name)
		return RunTunnel(ctx, p, dir+"cert.pem", dir+"key.pem", dir+"peer.pem", ready)
	case serviceprofile.Naive:
		return runNaive(ctx, name, p, ready)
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

// ReadSecret reads the secret of an ipsec link from a file.
func ReadSecret(path string) ([]byte, error) {
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	return readKey(dir, filepath.Base(path))
}

// linkSecret returns the secret of an ipsec link: the file an administrator
// put on both ends or, in a fleet, what the identities of both nodes give.
func linkSecret(dir string) ([]byte, error) {
	secret, err := ReadSecret(filepath.Join(dir, "secret"))
	if !serviceprofile.Fleet() || !errors.Is(err, os.ErrNotExist) {
		return secret, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "peer"))
	if err != nil {
		return nil, err
	}
	peer, err := config.ParsePublicKey(string(raw))
	if err != nil {
		return nil, err
	}
	id, err := crypto.LoadIdentity("identity.key")
	if err != nil {
		return nil, err
	}
	return id.Shared(peer, "marmot ipsec link")
}

// runNaive writes the naive configuration and supervises the external binary.
// The administrator provides the naive executable and, on the server, the
// certificate for its real domain.
func runNaive(ctx context.Context, name string, p serviceprofile.Profile, ready func()) error {
	dir := serviceprofile.Credentials(name)
	pass, err := os.ReadFile(dir + "naive.pass")
	if err != nil {
		return err
	}
	cfg, err := serviceprofile.NaiveConfig(p, strings.TrimSpace(string(pass)))
	if err != nil {
		return err
	}
	path := dir + "naive.json"
	if err := os.WriteFile(path, cfg, 0o600); err != nil { //nolint:gosec // Config path is the service's own validated credential directory.
		return err
	}
	cmd := exec.CommandContext(ctx, "/usr/local/bin/naive", path) //nolint:gosec // Fixed executable, config is typed and validated.
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return err
	}
	ready()
	err = cmd.Wait()
	if ctx.Err() != nil {
		return nil
	}
	return errors.Join(err, errors.New("naive exited"))
}

// RunKernel serves a kernel link profile whose MTU is resolved.
func RunKernel(ctx context.Context, name string, p serviceprofile.Profile, ready func()) error {
	link := p.KernelLink()
	if tun.KernelSecret(p.Mode) {
		var err error
		if link.Secret, err = linkSecret(serviceprofile.Credentials(name)); err != nil {
			return err
		}
	}
	return link.Run(ctx, ready)
}
