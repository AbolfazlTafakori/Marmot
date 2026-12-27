package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"marmot/internal/store"
	"marmot/internal/telemetry"
)

func TestPanelLogRolesAndReconnect(t *testing.T) {
	f := newFixture(t)
	l, h := telemetry.NewLogger(io.Discard, new(slog.LevelVar), slog.LevelWarn)
	f.srv.cfg.Logs = h
	f.addAdmin("tech", ownerPassword, store.RoleOperator)
	f.addAdmin("reader", ownerPassword, store.RoleViewer)
	remote := namedFixture(t, "test-02")
	rl, rh := telemetry.NewLogger(io.Discard, new(slog.LevelVar), slog.LevelWarn)
	remote.srv.cfg.Logs = rh
	rl.Info("remote-server-only")
	var page telemetry.LogBatch
	if remote.login("root", ownerPassword).do("GET", "/api/v1/logs", nil, &page) != 200 || len(page.Records) == 0 {
		t.Fatal("remote hub")
	}
	l.Info("before")
	for _, user := range []string{"tech", "root", "reader"} {
		c := f.login(user, ownerPassword)
		var out telemetry.LogBatch
		status := c.do("GET", "/api/v1/logs", nil, &out)
		for _, row := range out.Records {
			if strings.Contains(string(row), "remote-server-only") {
				t.Fatal("log leak between nodes")
			}
		}
		if user == "reader" && status != 403 || user != "reader" && (status != 200 || len(out.Records) == 0) {
			t.Fatal(user, status)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		dial := func() (*websocket.Conn, *http.Response, error) {
			return websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.ts.URL, "http")+"/api/v1/logs/live?after="+fmt.Sprint(out.Through), &websocket.DialOptions{HTTPClient: c.hc})
		}
		conn, resp, err := dial()
		if user == "reader" {
			if err == nil || resp == nil || resp.StatusCode != 403 {
				t.Fatal("viewer")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conn.CloseNow()
		l.Info("between reconnects", "mask", "do-not-forward")
		conn, _, err = dial()
		if err != nil {
			t.Fatal(err)
		}
		_, msg, err := conn.Read(ctx)
		conn.CloseNow()
		if err != nil || json.Unmarshal(msg, &out) != nil || !strings.Contains(string(msg), "between reconnects") || strings.Contains(string(msg), "do-not-forward") {
			t.Fatal("resume", err)
		}
	}
}
