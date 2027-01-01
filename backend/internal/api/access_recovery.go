package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"marmot/internal/config"
	"marmot/internal/store"
)

type accessBackup struct {
	Base  string
	Allow []string
}

func accessChanged(x, y config.API) bool {
	return x.BasePath != y.BasePath || !slices.Equal(x.AllowIPs, y.AllowIPs)
}
func recoverAccess(path string) (bool, error) {
	raw, err := os.ReadFile(path + ".access-revert")
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 2 || fields["Allow"] == nil || fields["Base"] == nil || string(fields["Base"]) == "null" {
		return false, errors.New("invalid access record")
	}
	var old accessBackup
	if err := json.Unmarshal(raw, &old); err != nil {
		return false, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	doc, err := readTree(data)
	if err != nil {
		return false, err
	}
	section := asTable(doc["api"])
	doc["api"] = section
	delete(section, "base_path")
	delete(section, "allow_ips")
	if old.Base != "" {
		section["base_path"] = old.Base
	}
	if len(old.Allow) > 0 {
		section["allow_ips"] = old.Allow
	}
	out, err := encodeTree(doc)
	if err != nil {
		return false, err
	}
	if _, err = config.Parse(out); err != nil {
		return false, err
	}
	if err := writeFileAtomic(path, out); err != nil {
		return false, err
	}
	return true, os.Remove(path + ".access-revert")
}
func (s *Server) accessBlocked() error {
	b, err := sharedLoad(s.cfg.ConfigPath)
	if err != nil {
		return &apiError{409, "shared_review", "shared state needs review"}
	}
	if b.Pending != nil {
		return &apiError{409, "shared_pending", "finish or cancel the pending shared tunnel change first"}
	}
	return s.accessGuard()
}
func (s *Server) accessGuard() error {
	if s.restarts.busy {
		return &apiError{409, "restart_pending", "restart pending"}
	}
	if _, err := os.Stat(s.cfg.ConfigPath + ".access-revert"); !s.accessDeadline.IsZero() || !errors.Is(err, os.ErrNotExist) {
		return &apiError{409, "access_pending", "confirm panel access before making other changes"}
	}
	return nil
}
func (s *Server) applyConfig(data []byte) (*config.Loaded, []string, error) {
	if err := s.accessBlocked(); err != nil {
		return nil, nil, err
	}
	next, err := config.Parse(data)
	if err != nil {
		return nil, nil, &invalidConfig{resultFrom(err)}
	}
	old := s.cfg.Node.Config().API
	if !accessChanged(old, next.Config.API) {
		return s.applyFile(data, true)
	}
	journal := s.cfg.ConfigPath + ".access-revert"
	b, _ := json.Marshal(accessBackup{old.BasePath, old.AllowIPs})
	if err := writeFileAtomic(journal, b); err != nil {
		return nil, nil, err
	}
	loaded, warnings, err := s.applyFile(data, true)
	if err != nil {
		_ = os.Remove(journal)
		return nil, nil, err
	}
	duration := s.accessWindow
	if duration <= 0 {
		duration = 60 * time.Second
	}
	until := time.Now().Add(duration)
	s.accessDeadline = until
	s.accessRevision = loaded.Version
	time.AfterFunc(duration, func() { s.expireAccess(until) })
	return loaded, warnings, nil
}
func (s *Server) expireAccess(until time.Time) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.accessDeadline != until {
		return
	}
	if _, err := os.Stat(s.cfg.ConfigPath); errors.Is(err, os.ErrNotExist) {
		return
	}
	_, err := recoverAccess(s.cfg.ConfigPath)
	if err == nil {
		var current *config.Loaded
		current, err = config.LoadFile(s.cfg.ConfigPath)
		if err == nil {
			next := *s.cfg.Node.Config()
			next.API.BasePath = current.Config.API.BasePath
			next.API.AllowIPs = current.Config.API.AllowIPs
			err = s.cfg.Node.Reload(&next)
		}
	}
	if err != nil {
		s.log.Error("panel access recovery will retry")
		time.AfterFunc(time.Second, func() { s.expireAccess(until) })
		return
	}
	s.accessDeadline = time.Time{}
	s.accessRevision = ""
	_ = s.cfg.Store.AddAudit(context.Background(), store.AuditEntry{Admin: "system", Action: "config.access.reverted", Target: "api"})
}
func scopedCookie(w http.ResponseWriter, r *http.Request, base string, age int) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return
	}
	path := strings.TrimSuffix(base, "/")
	if path == "" {
		path = "/"
	}
	if age < 0 {
		c.Value = ""
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: c.Value, Path: path, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil, MaxAge: age}) //nolint:gosec // Match the login cookie on both local HTTP and TLS during a path change.
}
func (s *Server) confirmAccess(w http.ResponseWriter, r *http.Request, a *authCtx, expected string) {
	w, send := holdReply(w)
	defer send() // after the unlocks
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	path := s.cfg.ConfigPath + ".access-revert"
	raw, err := os.ReadFile(path)
	var old accessBackup
	_, version, readErr := s.readConfigFile()
	if err != nil || readErr != nil || json.Unmarshal(raw, &old) != nil || version != expected || s.accessRevision != expected || !time.Now().Before(s.accessDeadline) {
		s.writeConfigError(w, staleSetting())
		return
	}
	if err = os.Remove(path); err != nil {
		s.internal(w, err)
		return
	}
	s.accessDeadline = time.Time{}
	s.accessRevision = ""
	if strings.TrimSuffix(old.Base, "/") != s.normalizedBasePath() {
		scopedCookie(w, r, old.Base, -1)
	}
	scopedCookie(w, r, s.normalizedBasePath(), 0)
	s.audit(r, a, "config.access.confirmed", "api")
	writeJSON(w, 200, map[string]string{"version": version})
}
