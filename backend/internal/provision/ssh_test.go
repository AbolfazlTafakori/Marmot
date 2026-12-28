package provision

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestSSHExitProcess only lends its exit status to the fake runner.
func TestSSHExitProcess(t *testing.T) {
	if code, err := strconv.Atoi(os.Getenv("MARMOT_TEST_EXIT")); err == nil {
		os.Exit(code)
	}
}

type sshCall struct {
	args  []string
	stdin string
}

// fakeSSH records what would have run and answers with out or a failure.
func fakeSSH(t *testing.T, out string, fail error) (SSH, *[]sshCall) {
	t.Helper()
	calls := &[]sshCall{}
	s := SSH{Inventory: &Inventory{Controller: "https://panel.example", Identity: "/etc/marmot/id", KnownHosts: "/etc/marmot/hosts", Digest: strings.Repeat("a", 64)}}
	s.run = func(cmd *exec.Cmd) error {
		var in []byte
		if cmd.Stdin != nil {
			in, _ = io.ReadAll(cmd.Stdin)
		}
		*calls = append(*calls, sshCall{cmd.Args, string(in)})
		if _, err := io.WriteString(cmd.Stdout, out); err != nil {
			return err
		}
		return fail
	}
	return s, calls
}

var placeholder = regexp.MustCompile("@[A-Z]+@")

var testHost = Host{ID: "ir", IP: "203.0.113.5", SSHPort: 2222}

// stage returns the remote operation a recorded call runs.
func stage(t *testing.T, c sshCall) string {
	t.Helper()
	m := regexp.MustCompile(`op='\\''([a-z-]*)'\\''`).FindStringSubmatch(c.args[len(c.args)-1])
	if m == nil {
		t.Fatal("no operation in the remote script")
	}
	return m[1]
}

func upgradeOperation(t *testing.T) Operation {
	d := genDeployment(t)
	return Operation{Upgrade: true, Target: strings.Repeat("b", 64), Token: strings.Repeat("B", 26), Before: d}
}

func TestSSHCommandIsPinned(t *testing.T) {
	s, calls := fakeSSH(t, "  key \n", nil)
	out, err := s.Prepare(context.Background(), testHost, strings.Repeat("C", 26), []byte("binary"))
	if err != nil || out != "key" {
		t.Fatal(out, err)
	}
	c := (*calls)[0]
	for _, want := range []string{"BatchMode=yes", "StrictHostKeyChecking=yes", "UserKnownHostsFile=/etc/marmot/hosts",
		"GlobalKnownHostsFile=/dev/null", "IdentitiesOnly=yes", "IdentityAgent=none", "/etc/marmot/id", "2222", "root@203.0.113.5"} {
		if !slices.Contains(c.args, want) {
			t.Fatal("missing", want, c.args)
		}
	}
	if c.args[0] != "/usr/bin/ssh" || c.stdin != "binary" || stage(t, c) != "prepare" {
		t.Fatal(c.args[0], c.stdin, stage(t, c))
	}
}

func TestSSHStages(t *testing.T) {
	op := upgradeOperation(t)
	ctx, id := context.Background(), op.Token
	for _, tc := range []struct {
		want string
		call func(SSH) error
	}{
		{"inspect", func(s SSH) error { return s.Inspect(ctx, testHost, op) }},
		{"replace", func(s SSH) error { return s.Replace(ctx, testHost, op, nil) }},
		{"restore", func(s SSH) error { return s.Restore(ctx, testHost, op) }},
		{"check", func(s SSH) error { return s.Check(ctx, testHost) }},
		{"assets", func(s SSH) error { return s.Assets(ctx, testHost, id, nil) }},
		{"configure", func(s SSH) error { return s.Configure(ctx, testHost, id, nil) }},
		{"start", func(s SSH) error { return s.Start(ctx, testHost, id) }},
		{"rollback", func(s SSH) error { return s.Rollback(ctx, testHost, id) }},
		{"bundle", func(s SSH) error { return s.Bundle(ctx, testHost, id, nil) }},
		{"detach", func(s SSH) error { return s.Detach(ctx, testHost, op) }},
		{"stage-cert", func(s SSH) error { return s.Stage(ctx, testHost, op, nil) }},
		{"activate-cert", func(s SSH) error { return s.Activate(ctx, testHost, op) }},
	} {
		s, calls := fakeSSH(t, "", nil)
		if err := tc.call(s); err != nil || len(*calls) != 1 || stage(t, (*calls)[0]) != tc.want {
			t.Fatal(tc.want, err, len(*calls))
		}
		script := (*calls)[0].args[len((*calls)[0].args)-1]
		// With an operation every placeholder is filled in.
		if tc.want == "inspect" && placeholder.MatchString(script) {
			t.Fatal("unfilled", placeholder.FindString(script))
		}
	}
}

func TestSSHRestoreFollowsTheOperation(t *testing.T) {
	base := upgradeOperation(t)
	removed := base.Before.Plan
	removed.Exits = removed.Exits[:1]
	gone := base.Before.Plan.Exits[len(base.Before.Plan.Exits)-1]
	for _, tc := range []struct {
		name, want string
		host       Host
		change     func(*Operation)
	}{
		{"binary", "restore", testHost, func(*Operation) {}},
		{"renewal", "restore-cert", testHost, func(o *Operation) { o.Upgrade, o.Renew, o.Target = false, true, o.Before.Digest }},
		{"live", "revert-gen", testHost, func(o *Operation) { o.Live = true }},
		{"removed", "reattach", gone, func(o *Operation) { o.Upgrade, o.Next, o.Target = false, &removed, o.Before.Digest }},
		{"removed live", "resume-gen", gone, func(o *Operation) { o.Upgrade, o.Live, o.Next, o.Target = false, true, &removed, o.Before.Digest }},
	} {
		op := base
		tc.change(&op)
		s, calls := fakeSSH(t, "", nil)
		// An operation the plan rules refuse must not reach the host at all.
		err := s.Restore(context.Background(), tc.host, op)
		if !op.Valid("") {
			if err == nil || len(*calls) != 0 {
				t.Fatal(tc.name, "invalid operation ran")
			}
			continue
		}
		if err != nil || stage(t, (*calls)[0]) != tc.want {
			t.Fatal(tc.name, err)
		}
	}
}

func TestSSHFailures(t *testing.T) {
	ctx := context.Background()
	exit := func(code int) error {
		cmd := exec.Command(os.Args[0], "-test.run=^TestSSHExitProcess$") //nolint:gosec // the test binary itself
		cmd.Env = append(os.Environ(), "MARMOT_TEST_EXIT="+strconv.Itoa(code))
		return cmd.Run()
	}
	for code, want := range map[int]error{75: errDrain, 76: errLegacy} {
		s, _ := fakeSSH(t, "", exit(code))
		if err := s.Check(ctx, testHost); !errors.Is(err, want) {
			t.Fatal(code, err)
		}
	}
	s, _ := fakeSSH(t, "", exit(1))
	if err := s.Check(ctx, testHost); err == nil || errors.Is(err, errDrain) || errors.Is(err, errLegacy) || !strings.Contains(err.Error(), "SSH check failed") {
		t.Fatal(err)
	}
	s, _ = fakeSSH(t, strings.Repeat("x", 16401), nil)
	if err := s.Check(ctx, testHost); err == nil {
		t.Fatal("oversized output accepted")
	}
	s, calls := fakeSSH(t, "", nil)
	bad := upgradeOperation(t)
	bad.Token = "short"
	if err := s.Inspect(ctx, testHost, bad); err == nil || len(*calls) != 0 {
		t.Fatal("invalid operation ran")
	}
}

func TestSSHDue(t *testing.T) {
	op := upgradeOperation(t)
	for out, want := range map[string]bool{"due": true, "valid": false} {
		s, calls := fakeSSH(t, out, nil)
		due, err := s.Due(context.Background(), testHost, op)
		if err != nil || due != want || stage(t, (*calls)[0]) != "expiry" {
			t.Fatal(out, due, err)
		}
	}
	s, _ := fakeSSH(t, "maybe", nil)
	if _, err := s.Due(context.Background(), testHost, op); err == nil {
		t.Fatal("unknown answer accepted")
	}
}
