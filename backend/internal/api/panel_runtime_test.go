package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"marmot/internal/config"
	"marmot/internal/node"
	"marmot/internal/provision"
	_ "marmot/internal/transport/udp"
)

func TestPanelLifecycle(t *testing.T) {
	f := newFixture(t)
	s := f.srv
	s.bootstrap.inventory = &provision.Inventory{}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	base := "http://" + f.node.Config().API.Listen
	tr := &http.Transport{DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	for {
		req, err := http.NewRequestWithContext(ctx, "GET", base+"/readyz", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, e := tr.RoundTrip(req)
		if e == nil {
			_ = resp.Body.Close()
			if resp.StatusCode != 200 {
				t.Fatal(resp.StatusCode)
			}
			break
		}
		select {
		case err := <-done:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := s.renewGroups(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.bootstrap.busy.Store(true)
	if s.renewOne(t.Context(), provision.Deployment{}) == nil {
		t.Fatal("busy group")
	}
	s.bootstrap.busy.Store(false)
	if s.renewOne(t.Context(), provision.Deployment{}) == nil {
		t.Fatal("invalid group")
	}
	if err := f.store.BeginDeployment(t.Context(), "pending", []byte("{")); err != nil {
		t.Fatal(err)
	}
	if s.renewOne(t.Context(), provision.Deployment{}) == nil || s.recoverDeployment(t.Context()) == nil {
		t.Fatal("unreadable journal")
	}
}

func TestPanelFiles(t *testing.T) {
	f := newFixture(t)
	s := f.srv
	s.cfg.WebFS = fstest.MapFS{"assets/main.js": {Data: []byte("js")}, "index.html": {Data: []byte(`<script src="/assets/main.js"></script>`)}}
	for _, operation := range []struct {
		method, path string
		code         int
	}{{"GET", "/assets/main.js", 200}, {"HEAD", "/assets/main.js", 200}, {"GET", "/tunnels/one", 200}, {"HEAD", "/tunnels", 200}, {"GET", "/missing.js", 404}} {
		w := httptest.NewRecorder()
		s.serveEmbedded(w, httptest.NewRequest(operation.method, operation.path, nil), operation.path, "/ops")
		if w.Code != operation.code || operation.method == "HEAD" && w.Body.Len() != 0 {
			t.Fatal(operation, w.Code)
		}
		if operation.path == "/assets/main.js" && !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
			t.Fatal("asset caching")
		}
	}
	h := s.staticHandler()
	for _, tc := range []struct {
		method, path string
		code         int
	}{{"GET", "/index.html", 301}, {"HEAD", "/boot.js", 200}, {"GET", "/boot.js", 200}, {"POST", "/", 405}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.code {
			t.Fatal(tc, w.Code)
		}
	}
	if strings.Contains(quoteJS(`</script>"\`), "<") {
		t.Fatal("unsafe boot path")
	}
}

func TestPanelMaintenance(t *testing.T) {
	f := newFixture(t)
	c := f.login("root", ownerPassword)
	var state struct{ Reason string }
	const updates = "/api/v1/node/update"
	if code := c.do("GET", updates, nil, &state); code != 200 || state.Reason != "no_key" {
		t.Fatal(code, state)
	}
	for _, req := range []updateRequest{{Action: "check", Version: "v2.0.0"}, {Action: "rollback", Password: "invalid"}, {Action: "check", Confirm: true}} {
		if code := c.do("POST", updates, req, nil); code != 422 {
			t.Fatal(code)
		}
	}
	if code := c.do("POST", updates, updateRequest{Action: "check"}, nil); code != 409 {
		t.Fatal(code)
	}
	const certs = "/api/v1/node/certificates"
	const domain = "node.example"
	zone := strings.Repeat("a", 32)
	req := map[string]any{"domain": domain, "method": "dns-01", "zone": zone, "action": "issue"}
	expect := func(want int) {
		t.Helper()
		if code := c.do("POST", certs, req, nil); code != want {
			t.Fatalf("%v: got %d want %d", req["action"], code, want)
		}
	}
	expect(422)
	req["consent"] = true
	expect(409)
	req["action"] = "stage"
	expect(422)
	req["action"] = "invalid"
	expect(422)
	b := &f.srv.certificates
	plan := certPlan{Domain: domain, Method: "dns-01", Zone: zone, Staged: "dns-01." + zone, Enabled: true, Expires: time.Now().Add(48 * time.Hour), Next: time.Now().Add(time.Hour), Error: "rate_limited"}
	if !b.save(plan) {
		t.Fatal("save")
	}
	req["action"] = "issue"
	expect(429)
	plan.Error = ""
	if !b.save(plan) {
		t.Fatal("plan")
	}
	expect(422)
	if b.plans[domain].Error != "token" || !b.plans[domain].Enabled {
		t.Fatal("lost prior schedule")
	}
	req["action"] = "disable"
	expect(200)
	var view struct{ Plans map[string]certPlan }
	if code := c.do("GET", certs, nil, &view); code != 200 || len(view.Plans) != 1 || view.Plans[domain].Enabled || !view.Plans[domain].Next.IsZero() {
		t.Fatal(code)
	}
}

func TestPanelRevisionHistory(t *testing.T) {
	f := newFixture(t)
	c := f.login("root", ownerPassword)
	raw, err := os.ReadFile(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	for i := range maxConfigHistory + 2 {
		f.srv.saveHistorySnapshot(fmt.Appendf(nil, "%s\n# version %d\n", raw, i))
	}
	var rows []configRevisionView
	if code := c.do("GET", "/api/v1/config/history", nil, &rows); code != 200 || len(rows) != maxConfigHistory {
		t.Fatal(code, len(rows))
	}
	const path = "/api/v1/config/rollback"
	for _, tc := range []struct {
		rev  string
		code int
	}{{"", 400}, {"missing", 404}, {rows[1].Version, 428}} {
		if code := c.do("POST", path, rollbackRequest{Version: tc.rev}, nil); code != tc.code {
			t.Fatal(code)
		}
	}
	opts := map[string]any{"sni": "example.org", "ech_key": "private"}
	sanitized := stripSecretOpts(opts)
	if len(sanitized) != 1 || len(opts) != 2 || stripSecretOpts(map[string]any{"mask": "x"}) != nil {
		t.Fatal("redaction")
	}
	if copyMissingSecretOpts(nil, opts)["ech_key"] != "private" || copyMissingSecretOpts(map[string]any{"ech_key": "new"}, opts)["ech_key"] != "new" {
		t.Fatal("rehydration")
	}
	if !bytes.Equal(restoreSecretOpts(raw, nil), raw) {
		t.Fatal("missing live config")
	}
	active, err := config.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	active.Config.TransportListen[0].Options = opts
	if !bytes.Contains(restoreSecretOpts(raw, active.Config), []byte("private")) {
		t.Fatal("restore matching listener")
	}
	for _, q := range []string{"?range=1h", "?range=7d&node=node", "?range=24h&tunnel=web", "?range=30d"} {
		if code := c.do("GET", "/api/v1/console/history"+q, nil, nil); code != 200 {
			t.Fatal(q, code)
		}
	}
}

func TestPanelListenerEdits(t *testing.T) {
	l := config.TransportListen{Transport: "udp", PortRange: config.PortRange{Lo: 8100, Hi: 8105}}
	cfg := &config.Config{TransportListen: []config.TransportListen{l}, Peers: []config.Peer{
		{ID: "only", Endpoints: []config.Endpoint{{Transport: "udp", Ports: []uint16{8100}}}},
		{ID: "second", Endpoints: []config.Endpoint{{Transport: "udp", Ports: []uint16{8105, 8110}}}},
		{ID: "overlap", Endpoints: []config.Endpoint{{Transport: "udp", PortRange: config.PortRange{Lo: 8101, Hi: 8200}}}},
		{ID: "other", Endpoints: []config.Endpoint{{Transport: "tcp"}}}, {ID: "incoming"},
	}}
	peers, only := affectedPeers(cfg, l)
	if len(peers) != 4 || strings.Join(only, ",") != "only,incoming" {
		t.Fatal(peers, only)
	}
	cfg.API.Listen = "127.0.0.1:8106"
	cfg.Tunnels = []config.Tunnel{{ID: "web", Services: []config.TunnelService{{Port: 8107}}}}
	for _, port := range []int{8105, 8106, 8107} {
		if collision(cfg, -1, port, port) == nil {
			t.Fatal("collision", port)
		}
	}
	doc := map[string]any{"transport_listen": []map[string]any{{"transport": "udp", "port_range": "8100-8105"}}}
	out := map[string]any{}
	key := listenerID(l)
	for _, in := range []localEdit{{Operation: "update", Identity: key, Transport: "udp"}, {Operation: "other", Identity: key}, {Operation: "create", Transport: "unknown"}, {Operation: "create", Transport: "tcp", Port: 8200, ECHName: "bad"}, {Operation: "create", Transport: "tls", Port: 8200, Values: map[string]any{"cert_file": "missing"}}, {Operation: "create", Transport: "udp", Port: 8200, Values: map[string]any{"loopback_only": true}}} {
		if editListener(doc, cfg, in, out) == nil {
			t.Fatal(in)
		}
	}
	if err := editListener(doc, cfg, localEdit{Identity: key, Operation: "update", Transport: "udp", PortRange: "8200-8205"}, out); err != nil {
		t.Fatal(err)
	}
	if err := editListener(doc, cfg, localEdit{Identity: key, Operation: "delete"}, out); err != nil || doc["transport_listen"] != nil {
		t.Fatal(err)
	}
}

func TestPanelTunnelChanges(t *testing.T) {
	c := &config.Config{Tunnels: []config.Tunnel{{ID: "web"}}}
	for _, field := range strings.Fields("minReadyLanes targetActiveLanes warmStandbyLanes maxTotalLanes quotaBytes rateBps members services") {
		value := "-1"
		if field == "members" || field == "services" {
			value = "[]"
		}
		var req tunnelUpdateReq
		if err := json.Unmarshal(fmt.Appendf(nil, `{%q:%s}`, field, value), &req); err != nil {
			t.Fatal(err)
		}
		if updateCandidate(c, "web", req) == nil {
			t.Fatal("accepted", field)
		}
	}
	var req tunnelUpdateReq
	if err := json.Unmarshal([]byte(`{"mode":"relay","routing":"standby","minReadyLanes":1,"adaptiveLanes":true,"targetActiveLanes":2,"warmStandbyLanes":1,"maxTotalLanes":3,"failoverAfterSeconds":8,"failbackAfterSeconds":30,"failoverLoss":5,"allowAmbiguousRetry":true,"quotaReset":"daily","services":[{"id":"svc","kind":"port","direction":"exit","port":443,"targetPort":443}]}`), &req); err != nil {
		t.Fatal(err)
	}
	if updateCandidate(c, "absent", req) == nil {
		t.Fatal("absent tunnel")
	}
	if err := updateCandidate(c, "web", req); err != nil {
		t.Fatal(err)
	}
	tun := c.Tunnels[0]
	if tun.Policy.TargetActiveLanes != 2 || tun.Policy.MaxTotalLanes != 3 || tun.Policy.QuotaReset != "daily" || tun.Services[0].Direction() != "exit" {
		t.Fatal("lost fields")
	}
	if serviceTargets(tunnelServiceReq{Direction: "wrong"})[0] != "local://invalid" {
		t.Fatal("invalid direction")
	}
}

func TestPanelPathMetrics(t *testing.T) {
	now := time.Now()
	var p node.PathStatus
	p.Registered = now.Add(-time.Second)
	p.RTT = 100 * time.Millisecond
	p.BytesRecv = 500
	p.PathInfo.Loss = 0.25
	if standby := pathViewOf("one", &p, now); standby.Score != 0.5 || standby.Role != "standby" || standby.ThroughputBps != 4000 {
		t.Fatal(standby)
	}
	paths := []node.PathStatus{p}
	p.Active = true
	if pathViewOf("one", &p, now).Score != 1 {
		t.Fatal("unrated active")
	}
	p.Scored = true
	p.Score = 300
	p.Loss = 0.125
	if pathViewOf("one", &p, now).Score != 0.25 {
		t.Fatal("scored path")
	}
	peer := node.PeerStatus{Sessions: []node.SessionStatus{{Ready: true, Paths: append(paths, p)}}}
	status := statusView(node.Status{Peers: []node.PeerStatus{peer}}, now)
	if status.LossPct != 18.75 || status.BestRTTMs != 100 || status.Peers[0].ActivePaths != 1 || status.Peers[0].LossPct != 12.5 {
		t.Fatal("wrong path aggregation")
	}
}
