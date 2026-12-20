package provision

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

type certLab struct {
	fail                               string
	needed                             bool
	staged, switched, undone, verified atomic.Int32
}

func (l *certLab) step(s string) error {
	if l.fail == s {
		return errors.New("injected")
	}
	return nil
}
func (l *certLab) Due(context.Context, Host, Operation) (bool, error) {
	return l.needed, l.step("expiry")
}
func (l *certLab) Stage(_ context.Context, _ Host, _ Operation, raw []byte) error {
	if len(raw) == 0 {
		return errors.New("empty")
	}
	l.staged.Add(1)
	return l.step("stage")
}
func (l *certLab) Activate(context.Context, Host, Operation) error {
	if l.staged.Load() != 4 {
		return errors.New("unstaged")
	}
	l.switched.Add(1)
	return l.step("activate")
}
func (l *certLab) Restore(context.Context, Host, Operation) error { l.undone.Add(1); return nil }
func (l *certLab) Healthy(context.Context, Host, Deployment) error {
	if l.switched.Load() != 4 {
		return errors.New("premature")
	}
	l.verified.Add(1)
	return l.step("verify")
}
func (l *certLab) Begin(_ context.Context, op Operation) error {
	if !op.Valid("controller") {
		return errors.New("invalid")
	}
	return l.step("begin")
}
func (l *certLab) Complete(context.Context, Operation) error {
	if l.verified.Load() != 4 {
		return errors.New("unverified")
	}
	return l.step("commit")
}
func TestCertificateRotation(t *testing.T) {
	d := Deployment{Plan: example(), Digest: strings.Repeat("a", 64), Attempt: strings.Repeat("X", 26), Keys: map[string]string{}}
	for _, h := range d.Order() {
		k, err := crypto.GenerateIdentity()
		if err != nil {
			t.Fatal(err)
		}
		d.Keys[h.ID] = config.FormatPublicKey(k.PublicKey())
	}
	for _, mode := range Modes() {
		d.Plan.Mode = mode
		if !d.Plan.UsesCertificates() {
			continue
		}
		for _, test := range []struct {
			fail, stage string
			restored    int32
		}{{"", "ready", 0}, {"current", "current", 0}, {"expiry", "expiry", 0}, {"begin", "stage", 0}, {"stage", "stage", 1}, {"activate", "activate", 4}, {"verify", "verify", 4}, {"commit", "verify", 4}} {
			l := &certLab{needed: test.fail != "current", fail: test.fail}
			r := d.Renew(t.Context(), l, l)
			if r.Stage != test.stage || l.undone.Load() != test.restored {
				t.Fatal(mode, test.fail, r, l.undone.Load())
			}
		}
	}
}

func TestMixedCertificateExit(t *testing.T) {
	p := Plan{Mode: "tcp", ExtraModes: []string{"https"}}
	if !p.UsesCertificates() || !p.certificateExit(Host{}) || p.certificateExit(Host{Modes: []string{"tcp"}}) {
		t.Fatal("incorrect expiry targets")
	}
}
