package api

import (
	"testing"

	"marmot/internal/store"
)

func TestUpgradeRoles(t *testing.T) {
	f := newFixture(t)
	for _, role := range []store.Role{store.RoleViewer, store.RoleOperator, store.RoleOwner} {
		f.addAdmin(string(role), ownerPassword, role)
		c := f.login(string(role), ownerPassword)
		get, post := 403, 403
		if role == store.RoleOwner {
			get, post = 200, 409
			for _, k := range []string{"url", "key", "path", "force", "args", "config", "service", "command", "password", "version"} {
				if c.do("POST", "/api/v1/node/update", map[string]string{"action": "rollback", k: "unexpected"}, nil) != 422 {
					t.Fatal(k)
				}
			}
		}
		if c.do("GET", "/api/v1/node/update", nil, nil) != get || c.do("POST", "/api/v1/node/update", map[string]string{"action": "check"}, nil) != post {
			t.Fatal("role", role)
		}
	}
}
