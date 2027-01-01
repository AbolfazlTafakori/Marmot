package api

import (
	"net/netip"
	"slices"
	"strconv"
	"testing"

	"marmot/internal/config"
	"marmot/internal/store"
)

// The panel marks these ports as taken before a rule is sent.
func TestSteeringReportsProtectedPorts(t *testing.T) {
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	f.addAdmin("viewer", ownerPassword, store.RoleViewer)
	viewer := f.login("viewer", ownerPassword)
	panel := listenPort(t, f.node.Config().API.Listen)
	get := func() steeringView {
		t.Helper()
		var v steeringView
		if code := viewer.do("GET", "/api/v1/steering", nil, &v); code != 200 {
			t.Fatal(code)
		}
		return v
	}
	expect := func(want ...int) {
		t.Helper()
		slices.Sort(want)
		if got := get().ProtectedPorts; !slices.Equal(got, want) {
			t.Fatalf("protectedPorts %v, want %v", got, want)
		}
	}
	expect(22, panel) // the default, and the panel itself

	// Each of them is refused.
	for _, port := range get().ProtectedPorts {
		body := get()
		body.Ports = []portRuleView{{Port: port, Class: "tunneled", Protocols: []string{"tcp"}}}
		if code := owner.do("PUT", "/api/v1/steering", body, nil); code != 422 {
			t.Error("accepted protected port", port, code)
		}
	}

	metrics := freePort(t)
	if _, _, err := f.srv.mutateConfig(func(c *config.Config) error {
		c.Steering.ProtectedPorts = []uint16{2222, uint16(panel)}
		c.Telemetry.MetricsListen = "127.0.0.1:" + itoa(metrics)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	expect(2222, panel, int(metrics))

	// What was read can be sent back, and the list cannot be changed that way.
	body := get()
	body.ProtectedPorts = []int{}
	var after steeringView
	if code := owner.do("PUT", "/api/v1/steering", body, &after); code != 200 || len(after.ProtectedPorts) != 3 {
		t.Fatal("round trip", code, after.ProtectedPorts)
	}
	if got := f.node.Config().Steering.ProtectedPorts; !slices.Equal(got, []uint16{2222, uint16(panel)}) {
		t.Fatal("PUT changed the protected ports:", got)
	}
}

func listenPort(t *testing.T, addr string) int {
	t.Helper()
	ap, err := netip.ParseAddrPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	return int(ap.Port())
}

func itoa(p uint16) string { return strconv.Itoa(int(p)) }
