package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"marmot/internal/alerts"
	"marmot/internal/node"
)

// Keep the original private file for inspection. The marker contains no payload.
func isolate(path, id string) {
	slog.Warn("auxiliary file requires owner review; affected automation disabled", "file", id)
	if !needsReview(path) {
		f, err := os.OpenFile(path+".review", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			slog.Warn("cannot persist review marker", "file", id)
		} else {
			_ = f.Close()
		}
	}
	if err := os.Rename(path, path+".rejected-"+strconv.FormatInt(time.Now().UnixNano(), 10)); err != nil {
		slog.Warn("could not isolate auxiliary file", "file", id)
	}
}

func needsReview(path string) bool {
	_, err := os.Lstat(path + ".review")
	return !errors.Is(err, os.ErrNotExist)
}
func reviewPaths(path, dir string) map[string]string {
	return map[string]string{"access": path + ".access-revert", "shared": path + ".shared", "certificates": filepath.Join(dir, "acme", "plans.json"), "alerts": filepath.Join(dir, "panel-alerts.json"), "restarts": filepath.Join(dir, "panel-restarts.json"), "carriers": filepath.Join(dir, "carrier-permissions.json")}
}
func inspectFiles(path, dir string) {
	files := reviewPaths(path, dir)
	for id, valid := range map[string]func([]byte) bool{
		"alerts": alerts.ValidSnapshot, "carriers": node.ValidTrialPermissions,
		"certificates": func(raw []byte) bool {
			var plans map[string]certPlan
			if json.Unmarshal(raw, &plans) != nil || plans == nil {
				return false
			}
			for name := range plans {
				plan := plans[name]
				if name != plan.Domain || !validCertPlan(plan) || plan.Attempts < 0 {
					return false
				}
			}
			return true
		},
		"restarts": func(raw []byte) bool {
			var jobs map[string]restartJob
			if json.Unmarshal(raw, &jobs) != nil || jobs == nil {
				return false
			}
			for name := range jobs {
				job := jobs[name]
				if name == "" || !job.valid() {
					return false
				}
			}
			return true
		},
	} {
		raw, err := os.ReadFile(files[id])
		if !errors.Is(err, os.ErrNotExist) && (err != nil || !valid(raw)) {
			isolate(files[id], id)
		}
	}
}

func (s *Server) recoveryGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if needsReview(s.cfg.ConfigPath + ".access-revert") {
			// A panel bound to one public address is reached from that
			// address locally and through an SSH forward.
			if !fromThisHost(r) {
				writeError(w, http.StatusForbidden, "access_review", "local owner review required")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
func (s *Server) recoveryPanel(w http.ResponseWriter, r *http.Request, a *authCtx) {
	w, send := holdReply(w)
	defer send() // after the unlocks
	// Read the whole request before locking: a client that stalls halfway
	// must not hold back the automatic access revert.
	var raw []byte
	if r.Method == http.MethodPost {
		var ok bool
		if raw, ok = readBody(w, r, 1024); !ok {
			return
		}
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	files := reviewPaths(s.cfg.ConfigPath, s.restarts.running.DataDir)
	if r.Method == http.MethodPost {
		var input struct{ File string }
		if !sharedDecode(raw, &input) || files[input.File] == "" {
			writeError(w, 422, "invalid", "unknown warning")
			return
		}
		if err := os.Remove(files[input.File] + ".review"); err != nil {
			writeError(w, 409, "review", "review unavailable")
			return
		}
		s.audit(r, a, "recovery.acknowledge", input.File)
	}
	warnings := []string{}
	for id, file := range files {
		if needsReview(file) {
			warnings = append(warnings, id)
		}
	}
	writeJSON(w, 200, warnings)
}
