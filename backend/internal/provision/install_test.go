package provision

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
	_ "marmot/internal/transport/tcp"
	_ "marmot/internal/transport/udp"
)

type lab struct {
	t        *testing.T
	calls    []string
	fail     string
	attempt  string
	keys     map[string]string
	released bool
}

func (l *lab) step(action string) error {
	l.calls = append(l.calls, action)
	if action == l.fail {
		return errors.New("injected")
	}
	return nil
}
func (l *lab) Check(_ context.Context, h Host) error { return l.step("check " + h.ID) }
func (l *lab) Prepare(_ context.Context, h Host, id string, _ []byte) (string, error) {
	if id == "" || l.attempt != "" && id != l.attempt {
		l.t.Fatal("wrong transaction")
	}
	l.attempt = id
	return l.keys[h.ID], l.step("prepare " + h.ID)
}
func (l *lab) Configure(_ context.Context, h Host, _ string, data []byte) error {
	cfg, err := config.Parse(data)
	if err != nil {
		l.t.Fatal(err)
	}
	c := cfg.Config
	if c.Node.ID != h.ID || len(c.Tunnels) != 1 || c.API.Listen != "127.0.0.1:7443" {
		l.t.Fatal("incorrect config")
	}
	if strings.HasPrefix(h.ID, "ir") {
		if len(c.Peers) != 2 || len(c.Peers[0].Endpoints) != 2 || c.Tunnels[0].Members[1].Priority != 2 {
			l.t.Fatal("missing standby")
		}
	} else if c.Tunnels[0].Services[0].Bind != "127.0.0.1" {
		l.t.Fatal("exit port exposed")
	}
	return l.step("config " + h.ID)
}
func (l *lab) Start(_ context.Context, h Host, _ string) error { return l.step("start " + h.ID) }
func (l *lab) Rollback(_ context.Context, h Host, id string) error {
	if id != l.attempt {
		l.t.Fatal("wrong rollback")
	}
	_ = l.step("rollback " + h.ID)
	if h.ID == "nl" {
		return errors.New("link down")
	}
	return nil
}
func (l *lab) Reserve(keys map[string]string) error { return l.step("reserve") }
func (l *lab) Commit(context.Context, Plan) error   { return l.step("commit") }
func (l *lab) Release()                             { l.released = true }

func example() Plan {
	return Plan{ID: "ha", Entries: []Host{{ID: "ir", IP: "192.0.2.1", SSHPort: 22}, {ID: "ir2", IP: "192.0.2.2", SSHPort: 22}}, Exits: []Host{{ID: "de", IP: "198.51.100.1", SSHPort: 22}, {ID: "nl", IP: "2001:db8::1", SSHPort: 22}}, ListenPort: 9000, TransportPort: 19000, TargetPort: 8443}
}

func TestDeploymentStages(t *testing.T) {
	p := example()
	v := Inventory{Binary: filepath.Join(t.TempDir(), "marmot"), Digest: fmt.Sprintf("%x", sha256.Sum256([]byte("binary")))}
	if err := os.WriteFile(v.Binary, []byte("binary"), 0600); err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{}
	for _, h := range p.hosts() {
		id, err := crypto.GenerateIdentity()
		if err != nil {
			t.Fatal(err)
		}
		keys[h.ID] = config.FormatPublicKey(id.PublicKey())
	}
	for _, h := range p.hosts() {
		if _, err := p.Config(h, keys); err != nil {
			t.Fatal(err)
		}
	}
	for fail, want := range map[string]string{"": "ready", "check ir2": "preflight", "prepare nl": "identity", "config ir": "config", "reserve": "enroll", "start ir": "start", "commit": "verify"} {
		l := &lab{t: t, keys: keys, fail: fail}
		got := v.Install(t.Context(), p, l, l)
		if got.Stage != want {
			t.Fatalf("%s: %+v %v", fail, got, l.calls)
		}
		if fail == "" {
			if !slices.Equal(l.calls[len(l.calls)-5:], []string{"start de", "start nl", "start ir", "start ir2", "commit"}) {
				t.Fatal(l.calls)
			}
		} else if want == "preflight" {
			if len(l.calls) != 4 {
				t.Fatal(l.calls)
			}
		} else if !slices.Equal(got.Unconfirmed, []string{"nl"}) || l.calls[len(l.calls)-1] != "rollback de" {
			t.Fatal(got, l.calls)
		}
		if l.released != (want == "start" || want == "verify") {
			t.Fatal("reservation leak", want)
		}
	}
	v.Digest = strings.Repeat("0", 64)
	l := &lab{t: t}
	if v.Install(t.Context(), p, l, l).Stage != "binary" || len(l.calls) > 0 {
		t.Fatal("unverified binary sent")
	}
}

func TestPlanBoundaries(t *testing.T) {
	f := filepath.Join(t.TempDir(), "inventory")
	v := Inventory{Controller: "https://control.example/panel", Identity: "/keys/id", KnownHosts: "/keys/known", Binary: "/bin/marmot", Digest: strings.Repeat("a", 64), Plans: []Plan{example()}}
	load := func() (*Inventory, error) {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(f, raw, 0600); err != nil {
			t.Fatal(err)
		}
		return Load(f, "central")
	}
	got, err := load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = got.Find("ha", "stale"); err == nil {
		t.Fatal("accepted stale inventory")
	}
	if _, err = got.Find("ha", got.Revision); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"http://test", "https://u@controller", "https://host/path\nExecStart=x", "https://host/$HOME", "https://host/%n"} {
		v.Controller = bad
		if _, err = load(); err == nil {
			t.Fatal(bad)
		}
	}
	for _, bad := range []string{"127.0.0.1", "0.0.0.0", "-oProxyCommand=x", "198.51.100.1"} {
		p := example()
		p.Entries[0].IP = bad
		if p.validate("central") == nil {
			t.Fatal(bad)
		}
	}
}
