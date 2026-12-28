package api

import (
	"context"
	"net/http"
	"os"
	"sync"
	"time"

	"marmot/internal/config"
	"marmot/internal/update"
)

type panelUpdater struct {
	mu                              sync.Mutex
	backup, owner, revision, latest string
	until                           time.Time
	generation                      uint64
	// Set once by New: where the root helper keeps its state, and how a
	// request reaches it.
	dir   string
	queue func(root string, s update.PanelResult, action string) error
}
type updateRequest struct {
	Action   string `json:"action"`
	Password string `json:"password"`
	Version  string `json:"version"`
	Confirm  bool   `json:"confirm"`
}

func (s *Server) updatePanel(w http.ResponseWriter, r *http.Request, a *authCtx) {
	w, send := holdReply(w)
	defer send() // after the unlocks
	var req updateRequest
	if r.Method == "POST" {
		raw, ok := readBody(w, r, sharedBodyLimit)
		if !ok {
			return
		}
		if !sharedDecode(raw, &req) || req.Action != "backup" && req.Password != "" || req.Action != "install" && req.Version != "" || req.Confirm && req.Action != "install" && req.Action != "rollback" {
			writeError(w, 422, "invalid_action", "unexpected update parameter")
			return
		}
	}
	u := &s.updater
	// Operations take turns. Reading the status does not: a release check
	// holds its turn for up to 25 s and the page has to load meanwhile.
	if r.Method != http.MethodGet {
		u.mu.Lock()
		defer u.mu.Unlock()
	}
	state, e := update.PanelState(u.dir)
	reason := ""
	if !s.cfg.SignedUpdates {
		reason = "no_key"
	} else if _, err := os.Stat("/.dockerenv"); err == nil || os.Getenv("container") != "" {
		reason = "container"
	} else if e != nil || os.Getenv("MARMOT_UPDATE_HELPER") != "1" || s.cfg.UpdateCheck == nil || s.cfg.UpdateBackup == nil {
		reason = "no_helper"
	}
	queued, late := update.Pending(u.dir, s.now())
	out := map[string]any{"current": s.cfg.Version, "result": state, "reason": reason, "helperTimeout": late}
	if r.Method == http.MethodGet {
		out["queued"] = queued
	}
	if r.Method == "GET" {
		writeJSON(w, 200, out)
		return
	}
	if reason != "" {
		writeError(w, 409, reason, "manual update required")
		return
	}
	switch req.Action {
	case "check":
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		v, err := s.cfg.UpdateCheck(ctx)
		if err != nil {
			writeError(w, 502, "release_unavailable", "cannot reach or verify the signed release")
			return
		}
		u.latest = v
		out["latest"] = v
		out["newer"] = update.Newer(v, s.cfg.Version) && update.ValidPanelAction("install "+v)
	case "backup":
		// Held over the whole backup: the revision recorded below must be the
		// one the backup contains, or an install could follow a stale copy.
		s.cfgMu.Lock()
		defer s.cfgMu.Unlock()
		raw, err := os.ReadFile(s.cfg.ConfigPath)
		if err != nil {
			writeError(w, 500, "backup_failed", "cannot read configuration")
			return
		}
		name, err := s.cfg.UpdateBackup(s.cfg.ConfigPath, s.cfg.Node.Config().API.DataDir, req.Password)
		if err != nil {
			writeError(w, 422, "backup_failed", "encrypted backup failed")
			return
		}
		u.owner = a.admin.ID
		u.revision = config.Version(raw)
		u.generation = state.Generation
		u.backup = name
		u.until = time.Now().Add(10 * time.Minute)
		out["backup"] = name
	case "install", "rollback":
		s.cfgMu.Lock()
		defer s.cfgMu.Unlock()
		raw, err := os.ReadFile(s.cfg.ConfigPath)
		if !req.Confirm || u.backup == "" || time.Now().After(u.until) || u.owner != a.admin.ID || state.Generation != u.generation || err != nil || config.Version(raw) != u.revision || s.accessBlocked() != nil {
			writeError(w, 409, "backup_required", "refresh backup and confirm")
			return
		}
		action := "rollback"
		if req.Action == "install" {
			if req.Version != u.latest || !update.Newer(req.Version, s.cfg.Version) {
				writeError(w, 409, "release_changed", "check version again")
				return
			}
			action = "install " + req.Version
		} else if req.Version != "" || state.Previous == "" {
			writeError(w, 409, "no_previous", "no previous version")
			return
		}
		if u.queue(u.dir, state, action) != nil {
			writeError(w, 409, "unavailable", "helper unavailable or busy")
			return
		}
		u.backup = ""
		out["queued"] = true
	default:
		writeError(w, 422, "invalid_action", "unknown operation")
		return
	}
	s.audit(r, a, "update."+req.Action, "local")
	writeJSON(w, 200, out)
}
