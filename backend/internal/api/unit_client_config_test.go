package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marmot/internal/serviceprofile"
	"marmot/internal/store"
)

func TestUnitClientConfigEndpoint(t *testing.T) {
	const edge, hubName, broken = "marmot-awg@edge", "marmot-awg@hub", "marmot-awg@broken"
	t.Setenv("MARMOT_MANAGED_UNITS", edge+" "+hubName+" "+broken)
	fleetDir(t)
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	f.addAdmin("ops", ownerPassword, store.RoleOperator)
	f.srv.units.dir = t.TempDir()
	profile := serviceprofile.Profile{Mode: "wireguard", Role: "client", Addr: "198.51.100.7:51820", Device: "wg0", Local: "10.0.0.2", Peer: "10.0.0.1", MTU: 1380}
	if err := profile.Validate(edge); err != nil {
		t.Fatal(err)
	}
	if _, err := saveProfile(f.srv.units.dir, edge, profile); err != nil {
		t.Fatal(err)
	}
	hub := profile
	hub.Role, hub.Addr = "server", "0.0.0.0:51820"
	if _, err := saveProfile(f.srv.units.dir, hubName, hub); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.srv.units.dir, broken+".json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := func(name string) string { return "/api/v1/system/units/" + name + "/client-config" }
	exports := func() int {
		n := 0
		for _, action := range auditActions(t, f) {
			if action == "unit.client_config" {
				n++
			}
		}
		return n
	}
	refused := func(c *client, url string, status int, code string) {
		t.Helper()
		var e errorView
		if got := c.do("GET", url, nil, &e); got != status || e.Code != code {
			t.Errorf("%s: %d %q, want %d %q", url, got, e.Code, status, code)
		}
	}

	refused(f.login("ops", ownerPassword), path(edge), 403, "forbidden")
	refused(owner, path("marmot-awg@other"), 404, "unknown_unit")
	refused(owner, path(broken), 500, "profile_read")
	refused(owner, path(edge), 400, "not_exportable") // no keys yet
	writeCred(t, edge, "private.key", "cGx1cw==")
	writeCred(t, edge, "peer.pub", "cGVlcg==")
	refused(owner, path(edge)+"?host=a%2Fb", 400, "bad_host")
	refused(owner, path(hubName), 400, "not_exportable")
	f.srv.units.busy.Store(edge, true)
	refused(owner, path(edge), 409, "busy")
	f.srv.units.busy.Delete(edge)
	if exports() != 0 {
		t.Fatal("refused exports were audited")
	}

	req, err := http.NewRequest(http.MethodGet, f.ts.URL+path(edge)+"?host=203.0.113.9:4500", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := owner.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != 200 || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatal(res.StatusCode, res.Header)
	}
	var v clientConfigView
	if code := owner.do("GET", path(edge)+"?host=203.0.113.9:4500", nil, &v); code != 200 || v.Kind != "wireguard" || v.Filename != edge+".conf" {
		t.Fatal(code, v.Kind, v.Filename)
	}
	for _, want := range []string{"PrivateKey = cGx1cw==", "Endpoint = 203.0.113.9:4500", "MTU = 1380"} {
		if !strings.Contains(v.Content, want) {
			t.Errorf("missing %q in %s", want, v.Content)
		}
	}
	// Handing out a private key is recorded, although it is a GET.
	if exports() != 2 {
		t.Fatal("exports audited:", exports())
	}
	// The slot is free again.
	if _, busy := f.srv.units.busy.Load(edge); busy {
		t.Fatal("unit left busy")
	}
}
