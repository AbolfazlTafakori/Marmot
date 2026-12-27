package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/update"
)

// Set at build time with -ldflags "-X main.releaseKey=ed25519:... -X main.releaseURL=...".
var (
	releaseKey string
	releaseURL = "https://github.com/AbolfazlTafakori/Marmot/releases/latest/download"
)

// cmdUpdate installs a newer signed release over the running binary.
func cmdUpdate(args []string, out io.Writer) error {
	return runUpdate(args, out, "", restart)
}

type restartCheck func(context.Context, string, string, string, io.Writer) error

func runUpdate(args []string, out io.Writer, pin string, checkHealth restartCheck) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	from := fs.String("from", releaseURL, "https URL or directory of the release")
	keyText := fs.String("key", releaseKey, "public key that must have signed it")
	check := fs.Bool("check", false, "only tell whether there is a newer release")
	force := fs.Bool("force", false, "install even if it is not newer")
	rollback := fs.Bool("rollback", false, "return to the binary before the last update")
	service := fs.String("restart", "", "systemd service to restart; if it is not healthy in 30 s, the old binary returns")
	path := fs.String("config", "/etc/marmot/marmot.toml", "configuration file, for the health check")
	if err := fs.Parse(args); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	if *rollback {
		return rollbackChecked(ctx, *service, exe, *path, out, checkHealth)
	}
	if *keyText == "" {
		return errors.New("this build has no release key; give the publisher's key with -key")
	}
	key, err := config.ParsePublicKey(*keyText)
	if err != nil {
		return err
	}
	src := update.Source{Base: *from}
	r, err := src.Latest(ctx, key)
	if err != nil {
		return err
	}
	if pin != "" && (pin != r.Version || !update.Newer(r.Version, version)) {
		return errReleaseChanged
	}
	if !update.Newer(r.Version, version) && !*force {
		fmt.Fprintf(out, "%s is up to date (the release is %s)\n", version, r.Version)
		return nil
	}
	if *check {
		fmt.Fprintf(out, "%s is available (this is %s)\n", r.Version, version)
		return nil
	}
	bin, err := src.Binary(ctx, r)
	if err != nil {
		return err
	}
	if err := update.Install(ctx, exe, bin, r.Version); err != nil {
		return err
	}
	fmt.Fprintf(out, "installed %s; the old binary is %s\n", r.Version, update.Previous(exe))
	if *service == "" {
		fmt.Fprintln(out, "restart marmot to use it")
		return nil
	}
	return finalizeUpdate(ctx, *service, exe, *path, out, r.Version, checkHealth)
}
func rollbackChecked(ctx context.Context, service, exe, path string, out io.Writer, checkHealth restartCheck) error {
	if err := update.Rollback(exe); err != nil {
		return err
	}
	if service != "" {
		if err := finalizeUpdate(ctx, service, exe, path, out, "previous version", checkHealth); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintln(out, "the previous binary is back")
	return err
}
func finalizeUpdate(ctx context.Context, service, exe, path string, out io.Writer, v string, checkHealth restartCheck) error {
	if err := checkHealth(ctx, service, exe, path, out); err != nil {
		if rerr := update.Rollback(exe); rerr != nil {
			return errors.Join(errFailedRecovery, err, rerr)
		}
		if again := checkHealth(ctx, service, exe, path, out); again != nil {
			return errors.Join(errFailedRecovery, err, again)
		}
		return errors.Join(errRestoredHealthy, fmt.Errorf("%s was not healthy and the old binary is back: %w", v, err))
	}
	return nil
}

// restart restarts service and waits until the node answers its health check.
func restart(ctx context.Context, service, exe, path string, out io.Writer) error {
	if service == "" {
		return nil
	}
	if o, err := exec.CommandContext(ctx, "systemctl", "restart", "--", service).CombinedOutput(); err != nil { //nolint:gosec // the operator's own argument
		return fmt.Errorf("restart %s: %w: %s", service, err, o)
	}
	var err error
	for range 30 {
		time.Sleep(time.Second)
		if err = exec.CommandContext(ctx, exe, "health", "-config", path).Run(); err == nil { //nolint:gosec // this program
			fmt.Fprintln(out, service, "is healthy")
			return nil
		}
	}
	return fmt.Errorf("%s: health check failed: %w", service, err)
}

// cmdSignRelease signs the files of a release directory.
func cmdSignRelease(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("sign-release", flag.ContinueOnError)
	dir := fs.String("dir", "", "directory with the release archives")
	v := fs.String("version", "", "version of the release, e.g. v1.2.3")
	keyFile := fs.String("key", "", "signing key made with: marmot keygen -out FILE")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" || *keyFile == "" {
		return errors.New("sign-release needs -dir, -version and -key")
	}
	id, err := crypto.LoadIdentity(*keyFile)
	if err != nil {
		return err
	}
	if err := update.Sign(*dir, *v, id.SigningKey()); err != nil {
		return err
	}
	fmt.Fprintf(out, "signed %s; public key %s\n", *v, config.FormatPublicKey(id.PublicKey()))
	return nil
}
