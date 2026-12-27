package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"marmot/internal/store"
	"marmot/internal/telemetry"
)

func (s *Server) panelLogs(w http.ResponseWriter, r *http.Request, a *authCtx) {
	if s.cfg.Logs == nil {
		writeError(w, 503, "unavailable", "log stream unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	after, _ := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
	epoch := r.URL.Query().Get("epoch")
	if !strings.HasSuffix(r.URL.Path, "/live") {
		writeJSON(w, 200, s.cfg.Logs.ReadLogs(epoch, after))
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = c.CloseNow() }()
	ctx := c.CloseRead(r.Context())
	tick := time.NewTicker(400 * time.Millisecond)
	defer tick.Stop()
	recheck := time.NewTicker(streamRecheck)
	defer recheck.Stop()
	send := func(batch telemetry.LogBatch) error {
		data, e := json.Marshal(batch)
		if e != nil {
			return e
		}
		wctx, cancel := context.WithTimeout(ctx, wsWriteTimeout)
		defer cancel()
		return c.Write(wctx, websocket.MessageText, data)
	}
	first := true
	for {
		batch := s.cfg.Logs.ReadLogs(epoch, after)
		if first || batch.Through != after || batch.Epoch != epoch {
			if send(batch) != nil {
				return
			}
			epoch, after = batch.Epoch, batch.Through
			first = false
		}
		select {
		case <-ctx.Done():
			return
		case <-recheck.C:
			if !s.streamAllowed(ctx, a, store.RoleOperator) {
				_ = c.Close(websocket.StatusPolicyViolation, "session ended")
				return
			}
		case <-tick.C:
		}
	}
}
