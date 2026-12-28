package api

import (
	"io"
	"regexp"
	"testing"

	"marmot/internal/config"
)

// openapi.yaml types these fields as arrays and objects, and the panel's
// types come from it; an empty Go slice or map must not turn into null.
func TestResponsesHaveNoNullCollections(t *testing.T) {
	a, _, _, _, _ := sharedFixtures(t)
	c := a.login("root", ownerPassword)
	raw := func(path string) string {
		t.Helper()
		resp, err := c.hc.Get(a.ts.URL + "/api/v1" + path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatal(path, resp.StatusCode, string(b))
		}
		return string(b)
	}
	if _, _, err := a.srv.mutateConfig(func(c *config.Config) error {
		c.TransportListen = append(c.TransportListen, config.TransportListen{Transport: "tcp", Port: freePort(t)})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	null := regexp.MustCompile(`"(\w+)":null`)
	for _, path := range []string{"/config/sections/listeners", "/peers/kharej-01/trials"} {
		if m := null.FindStringSubmatch(raw(path)); m != nil {
			t.Errorf("%s: %s is null", path, m[1])
		}
	}
	if w := restartOnlyWarnings(a.node.Config(), a.node.Config()); w == nil {
		t.Error("no warnings are sent as null")
	}
}
