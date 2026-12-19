package api

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"

	"marmot/internal/serviceprofile"
)

// TestProfileFleetHTTPS runs the actual coordinator against independently
// authenticated panels. The normal Go-only suite does not require Python.
func TestProfileFleetHTTPS(t *testing.T) {
	if os.Getenv("MARMOT_PROFILE_FLEET") != "1" {
		t.Skip("requires Python and scripts checkout")
	}
	type target struct {
		Panel   string                 `json:"panel"`
		Unit    string                 `json:"unit"`
		Profile serviceprofile.Profile `json:"profile"`
	}
	const unit = "marmot-awg@pair"
	t.Setenv("MARMOT_MANAGED_UNITS", unit)
	t.Setenv("MARMOT_MANAGED_PROFILES", "")
	pair := map[string]target{}
	var dirs []string
	var cert string
	for _, role := range []string{"server", "client"} {
		f := newFixture(t)
		dir := t.TempDir()
		dirs = append(dirs, dir)
		f.srv.units.dir = dir
		p := serviceprofile.Profile{Role: role, Mode: "awg", Device: "mt1", Addr: "0.0.0.0:1194", Local: "10.55.0.1", Peer: "10.55.0.2", MTU: 1400}
		if role == "client" {
			p.Local, p.Peer = p.Peer, p.Local
			p.Addr = "192.0.2.1:1194"
		}
		if _, err := saveProfile(dir, unit, p); err != nil {
			t.Fatal(err)
		}
		ts := httptest.NewTLSServer(f.srv.Handler())
		t.Cleanup(ts.Close)
		cert = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw}))
		p.MTU = 1300
		pair[role] = target{ts.URL, unit, p}
	}
	data, err := json.Marshal([]any{pair, cert, ownerPassword})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python", "-B", "-c", `
import json,ssl,sys
from unittest.mock import patch
from fleet_profiles import Panel,coordinate
pair,cert,password=json.load(sys.stdin)
panels={}
for endpoint in pair.values():
    base=endpoint["panel"]
    ctx=ssl.create_default_context(cadata=cert)
    p=Panel(base,context=ctx)
    with patch("builtins.input",return_value="root"),patch("getpass.getpass",side_effect=[password,""]):
        p.login()
    panels[base]=p
try:
    assert coordinate([pair],panels,lambda:True)==2
    assert coordinate([pair],panels,lambda:True)==0
finally:
    for panel in panels.values():
        panel.logout()
`)
	cmd.Dir = "../../../scripts"
	cmd.Stdin = bytes.NewReader(data)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, dir := range dirs {
		v, err := readProfile(dir, unit)
		if err != nil || v.Profile.MTU != 1300 {
			t.Fatal("change missing", err)
		}
	}
}
