package api

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"marmot/internal/store"
	"marmot/internal/telemetry"
)

func TestStreamsEndWithTheSession(t *testing.T) {
	f := newFixture(t)
	logger, hub := telemetry.NewLogger(&syncBuf{}, new(slog.LevelVar), 4)
	f.srv.cfg.Logs = hub
	f.addAdmin("op", ownerPassword, store.RoleOperator)
	c := f.login("op", ownerPassword)
	ctx, cancel := context.WithTimeout(t.Context(), 2*streamRecheck+5*time.Second)
	defer cancel()
	var conns []*websocket.Conn
	for _, path := range []string{"/api/v1/logs/live", "/api/v1/ws"} {
		conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.ts.URL, "http")+path, &websocket.DialOptions{HTTPClient: c.hc})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.CloseNow() }()
		if _, _, err = conn.Read(ctx); err != nil {
			t.Fatal(err)
		}
		conns = append(conns, conn)
	}
	if code := c.do("POST", "/api/v1/auth/logout", nil, nil); code >= 300 {
		t.Fatal(code)
	}
	time.Sleep(streamRecheck + 500*time.Millisecond)
	logger.Warn("after revocation")
	for _, conn := range conns {
		for {
			_, b, err := conn.Read(ctx)
			if ctx.Err() != nil {
				t.Fatal("stream outlived its session")
			}
			if err != nil {
				break
			}
			if bytes.Contains(b, []byte("after revocation")) {
				t.Fatal("stream delivers to a revoked session")
			}
		}
	}
}
