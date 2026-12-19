package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"marmot/internal/serviceprofile"
)

type unitRegistry struct {
	groups profileGroups
	dir    string
	names  []string
	run    func(context.Context, string, string) (string, error)
	busy   sync.Map
}
type unitView struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	Editable bool   `json:"editable,omitempty"`
}

var allowedUnit = serviceprofile.Name

func localUnits() (*unitRegistry, error) {
	u := &unitRegistry{names: strings.Fields(os.Getenv("MARMOT_MANAGED_UNITS")), run: systemUnit}
	if os.Getenv("MARMOT_MANAGED_PROFILES") == "1" {
		u.dir = serviceprofile.Directory
	}
	seen := map[string]bool{}
	for _, name := range u.names {
		if !allowedUnit.MatchString(name) || seen[name] || len(u.names) > 64 {
			return nil, errors.New("invalid or duplicate MARMOT_MANAGED_UNITS entry")
		}
		seen[name] = true
	}
	if err := u.loadGroups(); err != nil {
		return nil, err
	}
	return u, nil
}
func systemUnit(ctx context.Context, action, name string) (string, error) {
	if !allowedUnit.MatchString(name) {
		return "", errors.New("invalid service")
	}
	var args []string
	switch action {
	case "status":
		args = []string{"show", "--property=ActiveState", "--value", "--", name + ".service"}
	case "start", "stop", "restart":
		args = []string{"--no-ask-password", action, "--", name + ".service"}
	default:
		return "", errors.New("unsupported action")
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", args...) //nolint:gosec // Fixed executable and verb, only validated local unit names.
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}
func (u *unitRegistry) state(ctx context.Context, name string) unitView {
	state, err := u.run(ctx, "status", name)
	switch state {
	case "active", "inactive", "activating", "deactivating", "failed", "reloading":
	default:
		state = "unknown"
	}
	if err != nil {
		state = "unknown"
	}
	return unitView{name, state, u.dir != ""}
}
func (s *Server) listUnits(w http.ResponseWriter, r *http.Request, _ *authCtx) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	result := make([]unitView, len(s.units.names))
	for i, name := range s.units.names {
		result[i] = s.units.state(ctx, name)
	}
	writeJSON(w, http.StatusOK, result)
}
func (s *Server) changeUnit(w http.ResponseWriter, r *http.Request, a *authCtx) {
	var req struct{ Name, Action, Expected string }
	if !decodeJSON(w, r, &req) {
		return
	}
	name := ""
	for _, registered := range s.units.names {
		if registered == req.Name {
			name = registered
			break
		}
	}
	if name == "" {
		writeError(w, 404, "unknown_unit", "unregistered service")
		return
	}
	switch req.Action {
	case "start", "stop", "restart":
	default:
		writeError(w, 400, "bad_action", "invalid action")
		return
	}
	if _, busy := s.units.busy.LoadOrStore(name, true); busy {
		writeError(w, 409, "busy", "operation in progress")
		return
	}
	defer s.units.busy.Delete(name)
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	before := s.units.state(ctx, name)
	if before.State != req.Expected || !validTransition(before.State, req.Action) {
		writeError(w, 409, "unit_changed", "refresh service state")
		return
	}
	s.audit(r, a, "unit."+req.Action+".requested", name)
	_, err := s.units.run(ctx, req.Action, name)
	after := s.units.state(ctx, name)
	want := "active"
	if req.Action == "stop" {
		want = "inactive"
	}
	if err != nil || after.State != want {
		s.audit(r, a, "unit."+req.Action+".unconfirmed", name)
		writeError(w, 502, "unit_unconfirmed", "could not confirm service state")
		return
	}
	s.audit(r, a, "unit."+req.Action+".confirmed", name)
	writeJSON(w, 200, after)
}
func validTransition(state, action string) bool {
	if action == "start" {
		return state == "inactive" || state == "failed"
	}
	return state == "active"
}
