package api

import (
	"context"
	"errors"
	"testing"

	"marmot/internal/store"
)

func TestManagedUnits(t *testing.T) {
	const name = "marmot-tun@link1"
	const path = "/api/v1/system/units"
	for _, bad := range []string{"sshd", name + " " + name, "marmot-tun@../bad", "marmot-carrier@--bad"} {
		t.Setenv("MARMOT_MANAGED_UNITS", bad)
		if _, err := localUnits(); err == nil {
			t.Fatal(bad)
		}
	}
	t.Setenv("MARMOT_MANAGED_UNITS", name)
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	f.addAdmin("ops", ownerPassword, store.RoleOperator)
	ops := f.login("ops", ownerPassword)
	state := "inactive"
	f.srv.units.run = func(_ context.Context, action, id string) (string, error) {
		if id != name {
			return "", errors.New("unregistered")
		}
		switch action {
		case "start":
			state = "active"
		case "stop":
			state = "inactive"
		case "restart":
			return "", errors.New("failed")
		}
		return state, nil
	}
	var rows []unitView
	if ops.do("GET", path, nil, nil) != 403 || ops.do("POST", path, nil, nil) != 403 {
		t.Fatal("owner required")
	}
	if owner.do("GET", path, nil, &rows) != 200 || len(rows) != 1 || rows[0].State != "inactive" {
		t.Fatal(rows)
	}
	for _, tc := range []struct {
		id, action, expected string
		code                 int
	}{
		{"marmot-tun@other", "start", "inactive", 404},
		{name, "exec", "inactive", 400},
		{name, "start", "inactive", 200},
		{name, "start", "inactive", 409},
		{name, "restart", "active", 502},
		{name, "stop", "active", 200},
	} {
		if code := owner.do("POST", path, map[string]string{"name": tc.id, "action": tc.action, "expected": tc.expected}, nil); code != tc.code {
			t.Fatal(tc, code)
		}
	}
}
