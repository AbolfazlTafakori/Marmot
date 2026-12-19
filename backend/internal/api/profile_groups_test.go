package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"marmot/internal/serviceprofile"
	"marmot/internal/store"
)

func TestFleetProfileGroups(t *testing.T) {
	const name = "marmot-awg@pair"
	const path = "/api/v1/system/profile-groups"
	t.Setenv("MARMOT_MANAGED_UNITS", name)
	t.Setenv("MARMOT_MANAGED_PROFILES", "")
	t.Setenv("MARMOT_PROFILE_GROUPS", "")
	manager := newFixture(t)
	owner := manager.login("root", ownerPassword)
	manager.addAdmin("reader", ownerPassword, store.RoleViewer)
	reader := manager.login("reader", ownerPassword)
	var targets [2]profileTarget
	var fail atomic.Bool
	var dirs []string
	for i, role := range []string{"server", "client"} {
		remote := namedFixture(t, "remote-"+role)
		dir := t.TempDir()
		dirs = append(dirs, dir)
		remote.srv.units.dir = dir
		token := strings.Repeat([]string{"a", "b"}[i], 48)
		remote.srv.units.groups.Grants = map[string]string{name: token}
		p := serviceprofile.Profile{Role: role, Mode: "awg", Device: "mt1", Addr: "0.0.0.0:1194", Local: "10.55.0.1", Peer: "10.55.0.2", MTU: 1400}
		if i == 1 {
			p.Local, p.Peer = p.Peer, p.Local
			p.Addr = "192.0.2.1:1194"
		}
		if _, err := saveProfile(dir, name, p); err != nil {
			t.Fatal(err)
		}
		h := remote.srv.Handler()
		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if fail.Load() && i == 1 && r.Method == "PUT" {
				w.WriteHeader(503)
				return
			}
			h.ServeHTTP(w, r)
		}))
		t.Cleanup(ts.Close)
		targets[i] = profileTarget{ts.URL, name, token}
		manager.srv.units.groups.client = ts.Client()
	}
	g := &manager.srv.units.groups
	g.Targets = map[string][2]profileTarget{"pair": targets}
	if reader.do("GET", path, nil, nil) != 403 || reader.do("POST", path, groupRequest{}, nil) != 403 {
		t.Fatal("owner required")
	}
	var names []string
	if owner.do("GET", path, nil, &names) != 200 || len(names) != 1 || names[0] != "pair" {
		t.Fatal(names)
	}
	q := groupRequest{Action: "load", Groups: names}
	var items []groupItem
	if owner.do("POST", path, q, &items) != 200 || len(items) != 2 {
		t.Fatal("load", items)
	}
	wrong := targets[0]
	wrong.Token = targets[1].Token
	if _, err := g.remote(t.Context(), wrong, "GET", profileView{}); err == nil {
		t.Fatal("accepted wrong token")
	}
	items[0].Value.Profile.MTU = 1300
	q.Action = "preview"
	q.Items = items
	if owner.do("POST", path, q, nil) != 409 {
		t.Fatal("mismatch")
	}
	items[1].Value.Profile.MTU = 1300
	if owner.do("POST", path, q, nil) != 200 {
		t.Fatal("preview")
	}
	q.Action = "apply"
	fail.Store(true)
	if owner.do("POST", path, q, nil) != 409 {
		t.Fatal("missing failure")
	}
	for _, dir := range dirs {
		v, e := readProfile(dir, name)
		if e != nil || v.Profile.MTU != 1400 {
			t.Fatal("rollback", e)
		}
	}
	fail.Store(false)
	if owner.do("POST", path, q, nil) != 200 || owner.do("POST", path, q, nil) != 409 {
		t.Fatal("save or stale write")
	}
	for _, dir := range dirs {
		v, e := readProfile(dir, name)
		if e != nil || v.Profile.MTU != 1300 {
			t.Fatal("verification", e)
		}
	}
}

func TestProfileGroupConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "groups.json")
	t.Setenv("MARMOT_PROFILE_GROUPS", path)
	t.Setenv("MARMOT_MANAGED_UNITS", "")
	pair := [2]profileTarget{{"https://a.example", "marmot-awg@a", strings.Repeat("x", 48)}, {"https://b.example", "marmot-awg@b", strings.Repeat("y", 48)}}
	check := func(valid bool) {
		b, err := json.Marshal(map[string]any{"targets": map[string][2]profileTarget{"main": pair}})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = localUnits(); (err == nil) != valid {
			t.Fatal(err)
		}
	}
	check(true)
	pair[1].URL = "http://b.example"
	check(false)
	pair[1].URL = "https://b.example"
	pair[1].Unit = "marmot-carrier@b"
	check(false)
	pair[1].Unit = "marmot-awg@b"
	pair[1].Token = pair[0].Token
	check(false)
}

func TestFleetKernelGroups(t *testing.T) {
	a := serviceprofile.Profile{Device: "m1", Role: "server", Mode: "fou-gre", Source: "192.0.2.1", Addr: "192.0.2.2", Peer: "10.1.1.2", Local: "10.1.1.1", KernelPort: 41000, GREKey: 1, MTU: 1400}
	b := a
	b.Role = "client"
	b.Local, b.Peer = b.Peer, b.Local
	b.Addr, b.Source = b.Source, b.Addr
	if !paired(a, b) {
		t.Fatal("valid kernel pair")
	}
	b.GREKey++
	if paired(a, b) {
		t.Fatal("key mismatch")
	}
	a = serviceprofile.Profile{Mode: "awg", Role: "server", Device: "m2", Local: "10.2.1.1", Addr: "0.0.0.0:41000"}
	if !conflictingProfiles(a, b) || !conflictingProfiles(b, a) {
		t.Fatal("UDP port collision")
	}
	a.Addr = "0.0.0.0:41001"
	if conflictingProfiles(a, b) {
		t.Fatal("independent listeners")
	}
}
