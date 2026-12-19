// Command marmot-shabdiz starts one registered, unprivileged UDP service
// with Rakhsh's standard UDP or TCP carrier.
package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"

	"marmot/internal/serviceprofile"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func credential(root *os.Root, name string) (string, error) {
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, 128))
	if err != nil || len(data) >= 128 {
		return "", errors.New("invalid credential file")
	}
	value := strings.TrimSpace(string(data))
	b, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil || len(b) != 32 || base64.StdEncoding.EncodeToString(b) != value || [32]byte(b) == [32]byte{} {
		return "", fmt.Errorf("invalid %s", name)
	}
	return value, nil
}

func settings(name string, p serviceprofile.Profile, root *os.Root) (string, error) {
	if !strings.HasPrefix(name, "marmot-shabdiz@") || p.Validate(name) != nil {
		return "", errors.New("expected a registered Shabdiz service")
	}
	secret, err := credential(root, "private.key")
	if err != nil {
		return "", err
	}
	peer, err := credential(root, "peer.pub")
	if err != nil {
		return "", err
	}
	token, err := credential(root, "token")
	if err != nil {
		return "", err
	}
	if token == secret || token == peer || secret == peer {
		return "", errors.New("credentials must be distinct")
	}
	role, endpoint := "entry", "tunnel_listen"
	if p.Role == "client" {
		role, endpoint = "exit", "tunnel_connect"
	}
	// Rakhsh uses listen only on entry and target only on exit.
	return fmt.Sprintf("role = %q\ncarrier = %q\n%s = %q\nstatic_secret = %q\npeer_public = %q\ntoken = %q\n[[forward]]\nlisten = %q\ntarget = %q\nudp = true\n", role, p.Mode, endpoint, p.Addr, secret, peer, token, p.Peer, p.Peer), nil
}

func run(args []string) error {
	if len(args) != 1 || !strings.HasPrefix(args[0], "marmot-shabdiz@") {
		return errors.New("expected one Shabdiz service name")
	}
	name := args[0]
	p, err := serviceprofile.Load(name)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(serviceprofile.Credentials(name))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	data, err := settings(name, p, root)
	if err != nil {
		return err
	}
	// Keep the secret-bearing configuration off disk and out of argv.
	fd, err := unix.MemfdCreate("marmot-link", unix.MFD_ALLOW_SEALING)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	n, err := unix.Write(fd, []byte(data))
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_ADD_SEALS, unix.F_SEAL_SHRINK|unix.F_SEAL_GROW|unix.F_SEAL_WRITE|unix.F_SEAL_SEAL); err != nil {
		return err
	}
	return unix.Exec("/usr/local/bin/rakhsh", []string{"rakhsh", "run", "-c", fmt.Sprintf("/proc/self/fd/%d", fd)}, []string{"PATH=/usr/bin:/bin", "RUST_LOG=warn"})
}
