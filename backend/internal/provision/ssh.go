package provision

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

//go:embed bootstrap.sh
var remoteScript string

// SSH uses a pinned host file, a dedicated identity and no password prompts.
type SSH struct {
	Inventory *Inventory
	run       func(*exec.Cmd) error // tests replace the ssh process; nil runs it
}

type smallOutput struct{ buf bytes.Buffer }

func (w *smallOutput) Write(b []byte) (int, error) {
	if w.buf.Len()+len(b) > 16400 {
		return 0, errors.New("unexpected remote output")
	}
	return w.buf.Write(b)
}

func (s SSH) command(ctx context.Context, h Host, stage, attempt string, input []byte, updates ...Operation) (string, error) {
	v := s.Inventory
	// The script and operation are compiled into the controller. No HTTP
	// parameter or peer response is interpolated into a shell command.
	script := strings.NewReplacer("@OP@", stage, "@RUN@", attempt, "@SHA@", v.Digest, "@URL@", v.Controller).Replace(remoteScript)
	if len(updates) > 0 {
		op := updates[0]
		if !op.Valid("") || (!op.Upgrade && !op.Renew && op.Next == nil) || op.Token != attempt {
			return "", errors.New("invalid operation")
		}
		action := "stage"
		if op.Next != nil && op.Before.Plan.requiresCutover(*op.Next) {
			action = "reshape"
		}
		if op.Live && op.Next != nil && op.Before.Plan.MembershipChanged(*op.Next) {
			action = "members"
		}
		layout := "fixed"
		if op.Next != nil && op.Before.Plan.MembershipChanged(*op.Next) {
			t, _ := op.Next.topology()
			if len(t.managed) > 0 || op.Before.Plan.width() != t.width {
				layout = "dynamic"
			}
		}
		install := op.Before.installID(h.ID)
		if !op.Before.Plan.has(h.ID) {
			install = op.Token
		}
		handoff := "no"
		if op.removesEntry() {
			handoff = "yes"
		}
		redirect := "no"
		if stage == "pause-gen" && len(input) > 0 || stage == "detach" && op.Live && op.Before.Plan.entry(h.ID) && op.removesEntry() {
			redirect = "yes"
		}
		script = strings.NewReplacer("@HANDOFF@", handoff, "@REDIRECT@", redirect, "@LAYOUT@", layout, "@ACTION@", action, "@WINDOW@", strconv.Itoa(int(renewalWindow.Seconds())), "@INSTALL@", install, "@OLD@", op.Before.Digest, "@TARGET@", op.Target).Replace(script)
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh", //nolint:gosec // Validated inventory, pinned trusted host and fixed operations.
		"-F", "/dev/null", "-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes",
		"-o", "UserKnownHostsFile="+v.KnownHosts, "-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none", "-o", "UpdateHostKeys=no", "-o", "ClearAllForwardings=yes",
		"-o", "ConnectTimeout=8", "-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=2",
		"-i", v.Identity, "-p", strconv.Itoa(int(h.SSHPort)), "root@"+h.IP,
		"sh -c '"+strings.ReplaceAll(script, "'", "'\\''")+"'")
	var out smallOutput
	cmd.Stdout = &out
	cmd.Stdin = bytes.NewReader(input)
	cmd.WaitDelay = 2 * time.Second
	run := s.run
	if run == nil {
		run = (*exec.Cmd).Run
	}
	if err := run(cmd); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if exit.ExitCode() == 75 {
				return "", errDrain
			}
			if exit.ExitCode() == 76 {
				return "", errLegacy
			}
		}
		return "", fmt.Errorf("SSH %s failed: %w", stage, err)
	}
	return strings.TrimSpace(out.buf.String()), nil
}

// Inspect verifies the previous binary, service and installation identity.
func (s SSH) Inspect(ctx context.Context, h Host, op Operation) error {
	_, err := s.command(ctx, h, "inspect", op.Token, nil, op)
	return err
}

// Replace stages a verified binary and retains the current binary and state.
func (s SSH) Replace(ctx context.Context, h Host, op Operation, raw []byte) error {
	_, err := s.command(ctx, h, "replace", op.Token, raw, op)
	return err
}

// Restore reverts only an interrupted switch with the matching token.
func (s SSH) Restore(ctx context.Context, h Host, op Operation) error {
	if op.Live && op.Next != nil && !op.Next.has(h.ID) {
		_, err := s.step(ctx, h, op, "resume-gen", nil)
		return err
	}
	if op.Live {
		_, err := s.command(ctx, h, "revert-gen", op.Token, nil, op)
		return err
	}
	if op.Next != nil && !op.Next.has(h.ID) {
		_, err := s.command(ctx, h, "reattach", op.Token, nil, op)
		return err
	}
	stage := "restore"
	if op.Renew || op.Next != nil {
		stage = "restore-cert"
	}
	_, err := s.command(ctx, h, stage, op.Token, nil, op)
	return err
}

// Check checks a host for an existing installation.
func (s SSH) Check(ctx context.Context, h Host) error {
	_, err := s.command(ctx, h, "check", "", nil)
	return err
}

// Prepare stages the pinned binary and returns only the new public key.
func (s SSH) Prepare(ctx context.Context, h Host, id string, b []byte) (string, error) {
	return s.command(ctx, h, "prepare", id, b)
}

// Assets transfers a compiler-generated archive separately from node configuration.
func (s SSH) Assets(ctx context.Context, h Host, id string, b []byte) error {
	_, err := s.command(ctx, h, "assets", id, b)
	return err
}

// Configure validates a configuration before publishing a unit.
func (s SSH) Configure(ctx context.Context, h Host, id string, b []byte) error {
	_, err := s.command(ctx, h, "configure", id, b)
	return err
}

// Start enables the staged service and verifies its local readiness.
func (s SSH) Start(ctx context.Context, h Host, id string) error {
	_, err := s.command(ctx, h, "start", id, nil)
	return err
}

// Rollback disables only the matching installation.
func (s SSH) Rollback(ctx context.Context, h Host, id string) error {
	_, err := s.command(ctx, h, "rollback", id, nil)
	return err
}
