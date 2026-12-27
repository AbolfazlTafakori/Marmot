package api

import (
	"net/http/httptest"
	"testing"
	"time"

	"marmot/internal/config"
)

func TestConsoleSignedResources(t *testing.T) {
	manager := newFixture(t)
	remote := namedFixture(t, "remote-02")
	owner := manager.login("root", ownerPassword)
	var local consoleResources
	if owner.do("GET", "/api/v1/console/resources", nil, &local) != 200 || local.Role == "" {
		t.Fatal("local resources")
	}
	peer := fleetIdentity{"remote-02", config.FormatPublicKey(remote.node.PublicKey())}
	if owner.do("POST", "/api/v1/fleet", peer, nil) != 204 {
		t.Fatal("enrollment")
	}
	tls := httptest.NewTLSServer(manager.srv.Handler())
	defer tls.Close()
	remote.srv.fleet.url = tls.URL
	if err := remote.srv.pushReport(t.Context(), tls.Client()); err != nil {
		t.Fatal(err)
	}
	nodes, _ := manager.srv.fleet.views(time.Now())
	if len(nodes) != 1 || nodes[0].Report == nil || nodes[0].Report.Resources == nil || nodes[0].Report.Resources.Role == "" {
		t.Fatal("signed resources missing")
	}
	base := map[consoleLane]consoleTotals{}
	fleetSamples(nodes, nil, base)
	v := *nodes[0].Report.Resources
	v.In += 4096
	nodes[0].Report.Resources = &v
	samples := fleetSamples(nodes, base, map[consoleLane]consoleTotals{})
	if len(samples) != 2 || samples[1].BytesIn != 4096 {
		t.Fatal(samples)
	}
	manager.srv.sampleConsole(t.Context(), nil, time.Now())
	var out struct{ Ready, Samples int }
	if owner.do("GET", "/api/v1/console/history?range=1h&node=remote-02", nil, &out) != 200 || out.Ready != 1 || out.Samples != 1 {
		t.Fatal("missing fleet availability")
	}
}

func TestFleetRestartAndMissingMetrics(t *testing.T) {
	r := &consoleResources{In: 1000, Out: 3000}
	nodes := []fleetView{{State: "fresh", Report: &fleetReport{Running: true, Resources: r}}}
	first := map[consoleLane]consoleTotals{}
	fleetSamples(nodes, nil, first)
	r.In = 0
	r.Out = 5000
	next := map[consoleLane]consoleTotals{}
	for _, sample := range fleetSamples(nodes, first, next) {
		if sample.Scope == "console:node:" && (sample.BytesIn != 0 || sample.BytesOut != 0) {
			t.Error("counted traffic across restart")
		}
	}
	r.In = 23
	r.Out = 5042
	samples := fleetSamples(nodes, next, map[consoleLane]consoleTotals{})
	if len(samples) != 2 || samples[1].BytesIn != 23 || samples[1].BytesOut != 42 {
		t.Error("bad new baseline")
	}
	nodes[0].State = "stale"
	if len(fleetSamples(nodes, next, map[consoleLane]consoleTotals{})) != 1 {
		t.Error("stale traffic")
	}
}
