package api

import (
	"os"
	"path/filepath"
	"testing"

	"marmot/internal/serviceprofile"
	"marmot/internal/store"
)

func TestManagedUnitProfiles(t *testing.T) {
	const name = "marmot-carrier@edge"
	const path = "/api/v1/system/units/" + name + "/profile"
	const id = "a1234567-0000-4040-8040-a12345678901"
	t.Setenv("MARMOT_MANAGED_UNITS", name+" marmot-tun@link marmot-awg@vpn marmot-openvpn@vpn")
	t.Setenv("MARMOT_MANAGED_PROFILES", "")
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	f.addAdmin("ops", ownerPassword, store.RoleOperator)
	ops := f.login("ops", ownerPassword)
	if owner.do("GET", path, nil, nil) != 404 {
		t.Fatal("not opt-in")
	}
	dir := t.TempDir()
	f.srv.units.dir = dir
	if ops.do("PUT", path, nil, nil) != 403 || ops.do("GET", path, nil, nil) != 403 {
		t.Fatal("role")
	}
	var res profileView
	if owner.do("GET", path, nil, &res) != 200 || res.Revision != "" {
		t.Fatal("initial")
	}
	req := profileView{Profile: serviceprofile.Profile{Role: "client", Mode: "vision", Addr: "127.0.0.1:8001", Peer: "192.0.2.1:443", ServerName: "example.org", ID: id}}
	if ops.do("POST", path, req, nil) != 403 || owner.do("POST", path, req, &res) != 200 || res.Revision != "" || res.Profile.ID != "" || res.Profile.Peer != req.Profile.Peer {
		t.Fatal("preview")
	}
	if _, err := os.Stat(filepath.Join(dir, name+".json")); !os.IsNotExist(err) {
		t.Fatal("preview wrote profile")
	}
	if owner.do("PUT", path, req, &res) != 200 || res.Revision == "" || res.Profile.ID != "" {
		t.Fatal("save")
	}
	if owner.do("POST", path, req, nil) != 409 || owner.do("PUT", path, req, nil) != 409 {
		t.Fatal("overwrite")
	}
	if owner.do("GET", path, nil, &res) != 200 || res.Profile.ID != "" {
		t.Fatal("redaction")
	}
	res.Profile.Peer = "192.0.2.2:443"
	if owner.do("PUT", path, res, nil) != 200 {
		t.Fatal("edit")
	}
	got, err := readProfile(dir, name)
	if err != nil || got.Profile.ID != id || got.Profile.Peer != res.Profile.Peer {
		t.Fatal("preserve")
	}
	fstat, err := os.Stat(filepath.Join(dir, name+".json"))
	if err != nil || !fstat.Mode().IsRegular() {
		t.Fatal("file")
	}
	res = profileView{}
	const tp = "/api/v1/system/units/marmot-tun@link/profile"
	req = profileView{Profile: serviceprofile.Profile{Mode: "tun", Role: "server", Addr: "127.0.0.1:8001", Device: "mt0", Local: "fd44::1", Peer: "fd44::2", MTU: 1400, Far: "fd66::/64"}}
	if owner.do("PUT", tp, req, &res) != 200 {
		t.Fatal("tun create")
	}
	res.Profile.Far = "::/0"
	if owner.do("PUT", tp, res, nil) != 400 {
		t.Fatal("default route")
	}
	res.Profile.Far = "fd77::/64"
	if owner.do("PUT", tp, res, nil) != 200 {
		t.Fatal("tun edit")
	}

	for _, family := range []string{"awg", "openvpn"} {
		res = profileView{}
		path := "/api/v1/system/units/marmot-" + family + "@vpn/profile"
		mode := family
		if family == "openvpn" {
			mode += "-udp"
		}
		req = profileView{Profile: serviceprofile.Profile{Mode: mode, Role: "server", Addr: "0.0.0.0:1194", Device: "mt1", Local: "10.77.0.1", Peer: "10.77.0.2", MTU: 1400}}
		if owner.do("PUT", path, req, &res) != 200 || res.Revision == "" || res.Profile != req.Profile {
			t.Fatal(family, "create")
		}
		if owner.do("PUT", path, req, nil) != 409 || ops.do("GET", path, nil, nil) != 403 {
			t.Fatal(family, "permissions or revision")
		}
		res.Profile.Path = "/unexpected"
		if owner.do("PUT", path, res, nil) != 400 {
			t.Fatal(family, "carrier field")
		}
	}
}
