package provision

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

type genLab struct {
	mu      sync.Mutex
	fail    string
	actions []string
}

func (g *genLab) record(action string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.actions = append(g.actions, action)
	if action == g.fail {
		return errors.New("injected")
	}
	return nil
}
func (g *genLab) step(_ context.Context, h Host, _ Operation, action string, _ []byte) (string, error) {
	return "live", g.record(action + " " + h.ID)
}
func (g *genLab) Restore(_ context.Context, h Host, _ Operation) error {
	return g.record("restore " + h.ID)
}
func (g *genLab) Begin(_ context.Context, op Operation) error {
	if !op.Live || !op.Valid("") {
		return errors.New("invalid live intent")
	}
	return g.record("begin")
}
func (g *genLab) Healthy(_ context.Context, h Host, _ Deployment) error {
	return g.record("signed " + h.ID)
}
func (g *genLab) Complete(context.Context, Operation) error { return g.record("commit") }
func genDeployment(t *testing.T) Deployment {
	d := Deployment{Plan: example(), Keys: map[string]string{}, Digest: strings.Repeat("a", 64), Attempt: strings.Repeat("A", 26)}
	for _, h := range d.Order() {
		key, e := crypto.GenerateIdentity()
		if e != nil {
			t.Fatal(e)
		}
		d.Keys[h.ID] = config.FormatPublicKey(key.PublicKey())
	}
	return d
}
func TestGenerationBarriers(t *testing.T) {
	d := genDeployment(t)
	op := Operation{Upgrade: true, Target: strings.Repeat("b", 64), Token: strings.Repeat("B", 26), Before: d}
	for _, fail := range []string{"", "begin", "load-gen nl", "warm-gen ir", "check-gen ir2", "switch-gen de", "signed ir", "commit"} {
		g := &genLab{fail: fail}
		r := switchGeneration(t.Context(), g, g, op, []byte("upgrade"))
		all := strings.Join(g.actions, ",")
		if fail == "" {
			if r.Stage != "ready" || strings.Count(all, "finish-gen") != 4 || strings.Index(all, "commit") < strings.LastIndex(all, "signed") {
				t.Fatal(r, all)
			}
		} else if r.Stage == "ready" || strings.Contains(all, "finish-gen") || strings.Count(all, "restore ") != strings.Count(all, "load-gen ") {
			t.Fatal(fail, r, all)
		}
		if strings.Contains(all, "switch-gen") && (!strings.Contains(all, "check-gen ir2,switch-gen nl") || fail == "check-gen ir2") {
			t.Fatal(all)
		}
	}
	d.Plan.TransportPort = 65534
	if _, e := generationPayloads(d, true); e == nil {
		t.Fatal("second range overflow")
	}
}

type rotationLab struct {
	*genLab
	due     bool
	classic bool
}

func (l *rotationLab) step(ctx context.Context, h Host, op Operation, a string, raw []byte) (string, error) {
	if l.classic {
		return "classic", nil
	}
	return l.genLab.step(ctx, h, op, a, raw)
}
func (l *rotationLab) Due(context.Context, Host, Operation) (bool, error) { return l.due, nil }
func (l *rotationLab) Stage(context.Context, Host, Operation, []byte) error {
	return errors.New("busy classic node staged")
}
func (l *rotationLab) Activate(context.Context, Host, Operation) error {
	return errors.New("busy classic node restarted")
}

func TestBusyRenewal(t *testing.T) {
	d := genDeployment(t)
	for _, mode := range Modes() {
		d.Plan.Mode = mode
		if !d.Plan.UsesCertificates() {
			continue
		}
		for _, tc := range []struct {
			expired, classic, alt bool
			stage                 string
		}{
			{false, true, false, "current"}, {true, true, false, "drain"}, {true, false, false, "ready"}, {true, false, true, "ready"},
		} {
			d.Alternate = tc.alt
			l := &rotationLab{&genLab{}, tc.expired, tc.classic}
			result := d.RenewWithTraffic(t.Context(), l, l, true)
			if result.Stage != tc.stage {
				t.Fatal(mode, result, l.actions)
			}
		}
	}
}
func TestSecondGenerationLayouts(t *testing.T) {
	d := genDeployment(t)
	d.Plan.Exits = d.Plan.Exits[:1]
	d.Plan.Entries = d.Plan.Entries[:1]
	for _, m := range Modes() {
		d.Plan.Mode = m
		if m == "ip6gre" {
			d.Plan.Entries[0].IP = "2001:db8::1"
			d.Plan.Exits[0].IP = "2001:db8::2"
		} else {
			d.Plan.Entries[0].IP = "192.0.2.1"
			d.Plan.Exits[0].IP = "192.0.2.2"
		}
		if _, err := generationPayloads(d, true); err != nil {
			t.Errorf("%s: %v", m, err)
		}
	}
}
