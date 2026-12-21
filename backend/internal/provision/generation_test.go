package provision

import (
	"context"
	"errors"
	"reflect"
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

func TestKernelInterfaceStableAcrossSlots(t *testing.T) {
	p := genDeployment(t).Plan
	p.Entries, p.Exits = p.Entries[:1], p.Exits[:1]
	for _, m := range []string{"gre", "ip6gre", "xgre", "fou-gre", "gue-ipip", "ipip", "sit"} {
		p.Mode = m
		p.Entries[0].IP, p.Exits[0].IP = "192.0.2.1", "192.0.2.2"
		if m == "ip6gre" {
			p.Entries[0].IP, p.Exits[0].IP = "2001:db8::1", "2001:db8::2"
		}
		original, err := p.compileSlot(0)
		if err != nil {
			t.Fatal(m, err)
		}
		for _, slot := range []int{1, 2, 3, 4, 12, 65} {
			next, err := p.compileSlot(slot)
			if err != nil {
				t.Fatal(m, slot, err)
			}
			for id, l := range original {
				if len(l.files) == 0 || !reflect.DeepEqual(l.files, next[id].files) {
					t.Fatal(m, slot, id, "interface changed")
				}
				if reflect.DeepEqual(l, next[id]) {
					t.Fatal(m, slot, id, "worker endpoints overlap")
				}
			}
		}
	}
}

func TestDynamicSlots(t *testing.T) {
	d := genDeployment(t)
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"v2:f", "v2:10", 5}, {"v2:ffffffffffffffff", "v2:1", 64}, {"v2:1d", "v2:1", 1}, {"v2:f", "live:1", -1}, {"v2:0", "v2:1", -2}, {"v2:-1", "v2:1", -2}, {"v2:1" + strings.Repeat("0", 16384), "v2:1", -2},
	} {
		p := &slotProbe{genLab: &genLab{}, masks: map[string]string{"ir": tc.a, "ir2": "v2:1", "nl": "v2:1", "de": tc.b}, chosen: -1}
		op := Operation{Upgrade: true, Target: strings.Repeat("b", 64), Token: strings.Repeat("B", 26), Before: d}
		live, err := generationSupport(t.Context(), p, &op)
		if tc.want == -2 {
			if err == nil {
				t.Fatal("accepted invalid inventory")
			}
			continue
		}
		if err != nil || !live {
			t.Fatal(err)
		}
		result := switchGeneration(t.Context(), p, p, op, nil)
		if p.chosen != tc.want || (result.Stage == "ready") != (tc.want >= 0) {
			t.Fatal(tc.want, p.chosen, result)
		}
	}
}
func TestExtendedProfiles(t *testing.T) {
	p := genDeployment(t).Plan
	for _, mode := range Modes() {
		if mode == "ip6gre" {
			continue
		}
		p.Mode = mode
		p.Entries = p.Entries[:1]
		p.Exits = p.Exits[:1]
		for _, slot := range []int{4, 10, p.capacity() - 1} {
			if _, e := p.compileSlot(slot); e != nil {
				t.Fatal(mode, slot, e)
			}
		}
		if _, e := p.compileSlot(p.capacity()); e == nil {
			t.Fatal(mode)
		}
	}
}

type slotProbe struct {
	*genLab
	masks  map[string]string
	chosen int
}

func (p *slotProbe) step(ctx context.Context, h Host, op Operation, a string, raw []byte) (string, error) {
	if a == "probe-gen" {
		return p.masks[h.ID], nil
	}
	return p.genLab.step(ctx, h, op, a, raw)
}
func (p *slotProbe) Begin(ctx context.Context, op Operation) error {
	p.chosen = op.Slot
	return p.genLab.Begin(ctx, op)
}
func TestSlotUnionAndExhaustion(t *testing.T) {
	d := genDeployment(t)
	for _, tc := range []struct {
		extra string
		want  int
		stage string
	}{
		{"live:1", 2, "ready"}, {"live:5", 3, "ready"}, {"live:13", -1, "drain"}, {"live:16", -1, "invalid"}, {"classic", -1, "invalid"},
	} {
		p := &slotProbe{genLab: &genLab{}, masks: map[string]string{"ir": "live:3", "ir2": "live:1", "nl": "live:1", "de": tc.extra}, chosen: -1}
		op := Operation{Upgrade: true, Target: strings.Repeat("b", 64), Token: strings.Repeat("B", 26), Before: d}
		live, err := generationSupport(t.Context(), p, &op)
		if tc.stage == "invalid" {
			if err == nil {
				t.Fatal(tc)
			}
			continue
		}
		if err != nil || !live {
			t.Fatal(tc, err)
		}
		got := switchGeneration(t.Context(), p, p, op, nil)
		if got.Stage != tc.stage || p.chosen != tc.want {
			t.Fatal(tc, got, p.chosen)
		}
		if tc.want < 0 && len(p.actions) > 0 {
			t.Fatal("exhausted group mutated", p.actions)
		}
	}
}

func TestEmptySlicesCannotCreateUnrecoverablePlan(t *testing.T) {
	p := example()
	next := p
	next.Tunnels = []FleetTunnel{}
	next.Services = []FleetService{}
	next.ExtraModes = []string{}
	if p.CanReplace(next, "") {
		t.Fatal("empty slices disappear in the journal")
	}
}

func TestLivePlanUnderTraffic(t *testing.T) {
	d := genDeployment(t)
	next := d.Plan
	next.Tunnels = []FleetTunnel{{ID: "blue", Services: []FleetService{{ID: "web", ListenPort: 25001, TargetPort: 26001}}}}
	run := func(p Plan, fail string, classic bool) (Result, string) {
		lab := &rotationLab{genLab: &genLab{fail: fail}, classic: classic}
		r := d.ReconfigureWithTraffic(t.Context(), p, lab, lab, "ir")
		return r, strings.Join(lab.actions, ",")
	}
	if r, a := run(next, "", false); r.Stage != "ready" || strings.Count(a, "signed ") != 4 {
		t.Fatal(r, a)
	}
	if r, a := run(next, "signed ir", false); r.Stage == "ready" || strings.Count(a, "restore ") != 4 {
		t.Fatal(r, a)
	}
	if r, a := run(next, "", true); r.Stage != "drain" {
		t.Fatal(r, a)
	}
	policy := d.Plan
	policy.Routing = "balanced"
	if r, a := run(policy, "", false); r.Stage != "ready" {
		t.Fatal(r, a)
	}
	next.TargetPort++
	if r, a := run(next, "", false); r.Stage != "ready" || !d.Plan.requiresCutover(next) {
		t.Fatal(r, a)
	}
	next.Mode = "tls"
	if r, a := run(next, "", false); r.Stage != "drain" || a != "" {
		t.Fatal(r, a)
	}
	next.Mode = d.Plan.Mode
	next.TargetPort--
	d.Slot = 1
	next.Tunnels[0].Services[0].ListenPort = d.Plan.TransportPort + uint16(d.Plan.width())
	if r, a := run(next, "", false); r.Stage != "drain" || strings.Contains(a, "begin") {
		t.Fatal(r, a)
	}
}
