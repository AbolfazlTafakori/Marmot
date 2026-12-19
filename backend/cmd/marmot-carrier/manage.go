package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"marmot/internal/serviceprofile"
)

func dispatch(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 3 && args[0] == "profile" {
		bin := args[len(args)-1]
		p, err := serviceprofile.Load(args[1])
		if err != nil {
			return err
		}
		in, err = managedInput(args[1], p)
		if err != nil {
			return err
		}
		return runManaged(bin, in)
	}
	if len(args) == 0 {
		return render(in, out)
	}
	if len(args) != 2 || args[0] != "run" || !filepath.IsAbs(args[1]) {
		return errors.New("usage: marmot-carrier [run /absolute/path/to/xray]")
	}
	return runManaged(args[1], in)
}

func runManaged(bin string, in io.Reader) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return manage(ctx, bin, in, os.Stderr)
}

func managedInput(name string, p serviceprofile.Profile) (io.Reader, error) {
	if err := p.Validate(name); err != nil {
		return nil, err
	}
	if p.Mode != "vision" && p.Mode != "xhttp" {
		return nil, errors.New("expected carrier profile")
	}
	c := profile{Mode: p.Mode, Role: p.Role, ID: p.ID, ServerName: p.ServerName, Path: p.Path, Listen: netip.MustParseAddrPort(p.Addr)}
	if p.Role == "server" {
		dir := serviceprofile.Credentials(name)
		c.Local, c.CertFile, c.KeyFile = netip.MustParseAddrPort(p.Peer), dir+"cert.pem", dir+"key.pem"
	} else {
		c.Remote = netip.MustParseAddrPort(p.Peer)
		if p.Source != "" {
			c.Source = netip.MustParseAddr(p.Source)
		}
	}
	b, err := json.Marshal([]profile{c})
	return bytes.NewReader(b), err
}

func manage(ctx context.Context, bin string, in io.Reader, events io.Writer) error {
	if !filepath.IsAbs(bin) || (filepath.Base(bin) != "xray" && filepath.Base(bin) != "xray.exe") {
		return errors.New("absolute Xray executable required")
	}
	if _, err := exec.LookPath(bin); err != nil {
		return errors.New("missing Xray executable")
	}
	profiles, err := decode(in)
	if err != nil {
		return err
	}
	configs := make([]bytes.Buffer, len(profiles))
	for i := range profiles {
		if err := encode(profiles[i:i+1], &configs[i]); err != nil {
			return fmt.Errorf("profile %d: %w", i+1, err)
		}
	}
	// Validate every independent configuration before any process starts listening.
	for i := range configs {
		check, cancel := context.WithTimeout(ctx, 10*time.Second)
		cmd := exec.CommandContext(check, bin, "run", "-test", "-config", "stdin:") //nolint:gosec // Operator-selected absolute Xray path, fixed arguments. Profiles only reach stdin.
		cmd.Stdin = bytes.NewReader(configs[i].Bytes())
		err = cmd.Run()
		cancel()
		if err != nil {
			return fmt.Errorf("helper preflight %d: %w", i+1, err)
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := range configs {
		wg.Go(func() {
			report := func(state string) {
				mu.Lock()
				defer mu.Unlock()
				_, _ = fmt.Fprintf(events, "profile=%d mode=%s role=%s state=%s\n", i+1, profiles[i].Mode, profiles[i].Role, state)
			}
			supervise(ctx, func() error {
				cmd := exec.CommandContext(ctx, bin, "run", "-config", "stdin:") //nolint:gosec // Operator-selected absolute Xray path, fixed arguments. Profiles only reach stdin.
				cmd.Stdin = bytes.NewReader(configs[i].Bytes())
				if err := cmd.Start(); err != nil {
					return err
				}
				report("started")
				return cmd.Wait()
			}, report, 250*time.Millisecond)
		})
	}
	wg.Wait()
	return nil
}

// One failing listener never restarts its siblings. A stable run resets backoff.
func supervise(ctx context.Context, run func() error, report func(string), initial time.Duration) {
	delay := initial
	for ctx.Err() == nil {
		start := time.Now()
		err := run()
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			report("failed")
		} else {
			report("exited")
		}
		if time.Since(start) >= time.Minute {
			delay = initial
		}
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
		delay = min(30*time.Second, 2*delay)
	}
	report("stopped")
}
