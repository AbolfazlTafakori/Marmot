package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/store"
)

func TestFleetLifecycle(t *testing.T) {
	manager := newFixture(t)
	remote := namedFixture(t, "remote-02")
	owner := manager.login("root", ownerPassword)
	manager.addAdmin("reader", ownerPassword, store.RoleViewer)
	reader := manager.login("reader", ownerPassword)
	peer := fleetIdentity{"remote-02", config.FormatPublicKey(remote.node.PublicKey())}
	const path = "/api/v1/fleet"
	if code := reader.do("POST", path, peer, nil); code != 403 {
		t.Fatal(code)
	}
	if code := owner.do("POST", path, peer, nil); code != 204 {
		t.Fatal(code)
	}
	if code := owner.do("POST", path, peer, nil); code != 409 {
		t.Fatal(code)
	}
	tls := httptest.NewTLSServer(manager.srv.Handler())
	defer tls.Close()
	remote.srv.fleet.url = tls.URL
	if err := remote.srv.pushReport(t.Context(), tls.Client()); err != nil {
		t.Fatal(err)
	}
	var status struct {
		Nodes []fleetView `json:"nodes"`
	}
	if code := reader.do("GET", path, nil, &status); code != 200 || len(status.Nodes) != 1 || status.Nodes[0].State != "fresh" || !status.Nodes[0].Report.Running {
		t.Fatal(code, status)
	}
	f := manager.srv.fleet
	now := time.Now()
	rows, _ := f.views(now.Add(2 * time.Minute))
	if rows[0].State != "stale" {
		t.Fatal(rows)
	}
	reloaded, err := loadFleet(manager.store, "")
	if err != nil {
		t.Fatal(err)
	}
	rows, _ = reloaded.views(now)
	if len(rows) != 1 || rows[0].State != "pending" {
		t.Fatal(rows)
	}
	report := fleetReport{ID: peer.ID, Challenge: f.entries[peer.ID].nonce, At: now.Unix()}
	msg := signedReport{report, remote.node.Sign(report.message())}
	msg.Report.Streams++
	if f.accept(msg, now) {
		t.Fatal("altered report accepted")
	}
	msg.Report = report
	if f.accept(msg, now.Add(2*time.Minute)) || reloaded.accept(msg, now) {
		t.Fatal("expired challenge accepted")
	}
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if f.accept(msg, now) {
				accepted.Add(1)
			}
		})
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatal(accepted.Load())
	}
	for _, key := range []string{"wrong", peer.Key} {
		req, err := http.NewRequestWithContext(t.Context(), "DELETE", manager.ts.URL+path+"/"+peer.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-CSRF-Token", owner.csrf)
		req.Header.Set("If-Match", key)
		res, err := owner.hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if key == "wrong" && res.StatusCode != 409 || key == peer.Key && res.StatusCode != 204 {
			t.Fatal(res.StatusCode)
		}
	}
	if remote.srv.pushReport(t.Context(), tls.Client()) == nil {
		t.Fatal("revoked node accepted")
	}
	keys, err := manager.store.FleetKeys(t.Context())
	if err != nil || len(keys) != 0 {
		t.Fatal(keys, err)
	}
	for _, target := range []string{"http://example.org", "https://u:p@example.org", "https://example.org/?x=1"} {
		if _, err := loadFleet(manager.store, target); err == nil {
			t.Fatal(target)
		}
	}
}

func TestFleetTransportLimits(t *testing.T) {
	f := newFixture(t)
	tls := httptest.NewTLSServer(f.srv.Handler())
	defer tls.Close()
	res, err := tls.Client().Post(tls.URL+"/api/v1/fleet/report", "application/json", strings.NewReader(strings.Repeat(" ", 4097)+"{}"))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatal(res.StatusCode)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/fleet/remote/challenge", nil)
	w := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(w, req)
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
	var followed atomic.Bool
	redirect := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/other" {
			followed.Store(true)
			return
		}
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	f.srv.fleet.url = redirect.URL
	if f.srv.pushReport(t.Context(), redirect.Client()) == nil || followed.Load() {
		t.Fatal("followed redirect")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if f.srv.pushReport(ctx, redirect.Client()) == nil {
		t.Fatal("canceled push succeeded")
	}
}

func TestFleetChallengeChangesDuringSwitch(t *testing.T) {
	f := newFixture(t)
	for _, rejectBoth := range []bool{false, true} {
		var gets, posts atomic.Int32
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				ch := "aaaaaaaaaaaaaaaaaaaaaaaaaa"
				if gets.Add(1) > 1 {
					ch = "bbbbbbbbbbbbbbbbbbbbbbbbbb"
				}
				writeJSON(w, 200, ch)
				return
			}
			if posts.Add(1) == 1 || rejectBoth {
				w.WriteHeader(403)
				return
			}
			w.WriteHeader(204)
		}))
		f.srv.fleet.url = server.URL
		err := f.srv.pushReport(t.Context(), server.Client())
		server.Close()
		if (err != nil) != rejectBoth || gets.Load() != 2 || posts.Load() != 2 {
			t.Fatal(err, gets.Load(), posts.Load())
		}
	}
}
