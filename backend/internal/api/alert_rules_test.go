package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"marmot/internal/alerts"
	"marmot/internal/config"
	"marmot/internal/store"
)

func TestLocalAlertRoles(t *testing.T) {
	a := newFixture(t)
	b := namedFixture(t, "other-02")
	for _, role := range []store.Role{store.RoleViewer, store.RoleOperator, store.RoleOwner} {
		a.addAdmin(string(role), ownerPassword, role)
		c := a.login(string(role), ownerPassword)
		read, write := 200, 403
		if role == store.RoleViewer {
			read = 403
		}
		if role == store.RoleOwner {
			write = 200
		}
		path := "/api/v1/alerts/rules"
		if c.do("GET", path, nil, nil) != read || c.do("PUT", path, map[string]bool{"restart": true}, nil) != write {
			t.Fatal(role)
		}
	}
	incoming := make(chan string, 3)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var n alerts.Notice
		_ = json.NewDecoder(r.Body).Decode(&n)
		incoming <- n.Kind
		w.WriteHeader(204)
	}))
	defer mock.Close()
	cfg := *a.node.Config()
	cfg.Alerts = config.Alerts{WebhookURL: mock.URL}
	if err := a.node.Reload(&cfg); err != nil {
		t.Fatal(err)
	}
	b.srv.AlertMonitor.Restart("other", true, time.Now())
	a.srv.AlertMonitor.Restart("local", true, time.Now())
	ctx, end := context.WithCancel(t.Context())
	defer end()
	done := make(chan struct{})
	go func() { defer close(done); alerts.Run(ctx, a.node, slog.New(slog.DiscardHandler), a.srv.AlertMonitor) }()
	defer func() { end(); <-done }()
	select {
	case kind := <-incoming:
		if kind != "restart.failed" {
			t.Fatal("kind")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("delivery")
	}
}
