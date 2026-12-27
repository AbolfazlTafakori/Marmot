package api

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"

	"marmot/internal/store"
)

func (s *Server) consoleRoutes(mux *http.ServeMux) {
	const v = "/api/v1/console"
	mux.Handle("GET "+v+"/resources", s.authenticate(store.RoleViewer, false, s.consoleResources))
	mux.Handle("GET "+v+"/history", s.authenticate(store.RoleViewer, false, s.consoleHistory))
	mux.Handle("GET "+v+"/sessions", s.authenticate(store.RoleViewer, false, s.consoleSessions))
	mux.Handle("DELETE "+v+"/sessions/{id}", s.authenticate(store.RoleViewer, false, s.consoleSessions))
	mux.Handle("GET "+v+"/grants", s.authenticate(store.RoleOwner, false, s.consoleGrants))
	mux.Handle("POST "+v+"/grants", s.authenticate(store.RoleOwner, false, s.consoleGrants))
	mux.Handle("POST "+v+"/grants/{id}/{action}", s.authenticate(store.RoleOwner, false, s.consoleGrants))
	// Grant reads never accept cookie authentication.
	mux.HandleFunc("GET "+v+"/read/{scope}", s.readByGrant)
}
func (s *Server) consoleSessions(w http.ResponseWriter, r *http.Request, a *authCtx) {
	id := r.PathValue("id")
	list, err := s.cfg.Store.ConsoleSessions(r.Context(), a.admin.ID, a.session.TokenHash, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, 404, "not_found", "no such other session")
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	if id != "" {
		s.audit(r, a, "session.revoke", id)
		w.WriteHeader(204)
		return
	}
	writeJSON(w, 200, list)
}

type grantForm struct {
	Name  string `json:"name"`
	Scope string `json:"scope"`
	TTL   int    `json:"ttl"`
	Days  int    `json:"days"`
}

func (s *Server) consoleGrants(w http.ResponseWriter, r *http.Request, a *authCtx) {
	st := s.cfg.Store
	ctx := r.Context()
	if err := st.EnableConsole(ctx); err != nil {
		s.internal(w, err)
		return
	}
	if r.Method == "GET" || r.Method == "HEAD" {
		rows, err := st.Grants(ctx)
		if err != nil {
			s.internal(w, err)
			return
		}
		writeJSON(w, 200, rows)
		return
	}
	id, op := r.PathValue("id"), r.PathValue("action")
	secret := "mm_" + randomToken(32)
	if id == "" {
		var v grantForm
		if !decodeJSON(w, r, &v) {
			return
		}
		v.Name = strings.TrimSpace(v.Name)
		if len(v.Name) < 1 || len(v.Name) > 80 || strings.IndexFunc(v.Name, unicode.IsControl) >= 0 || v.TTL < 1 || v.TTL > 365 || v.Days < 0 || v.Days > 365 {
			writeError(w, 400, "bad_grant", "supply a name and a lifetime of 1–365 days")
			return
		}
		switch v.Scope {
		case "status", "traffic", "tunnels":
		default:
			writeError(w, 400, "bad_scope", "unknown read scope")
			return
		}
		now := s.now()
		id = randomToken(16)
		op = "create"
		g := store.Grant{ID: id, Owner: a.admin.ID, Name: v.Name, Scope: v.Scope, Days: v.Days, Created: now.UnixMilli(), Expires: now.Add(time.Duration(v.TTL) * 24 * time.Hour).UnixMilli()}
		if err := st.AddGrant(ctx, g, tokenHash(secret)); err != nil {
			s.internal(w, err)
			return
		}
	} else if err := st.EditGrant(ctx, id, op, tokenHash(secret)); err != nil {
		s.internalUnless(w, err, store.ErrNotFound, 404, "not_found", "no such grant or action")
		return
	}
	s.audit(r, a, "grant."+op, id)
	if op == "create" || op == "rotate" {
		writeJSON(w, 200, map[string]string{"id": id, "secret": secret})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) readByGrant(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	deny := func() { writeError(w, 401, "unauthorized", "invalid or expired grant") }
	if r.Method != "GET" || r.TLS == nil {
		deny()
		return
	}
	scope := r.PathValue("scope")
	if scope != "status" && scope != "traffic" && scope != "tunnels" {
		deny()
		return
	}
	secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(secret, "mm_") || len(secret) > 100 {
		deny()
		return
	}
	g, err := s.cfg.Store.UseGrant(r.Context(), tokenHash(secret), scope)
	if err != nil {
		deny()
		return
	}
	admin, err := s.cfg.Store.AdminByID(r.Context(), g.Owner)
	if err != nil || admin.Role != store.RoleOwner || admin.MustChangePassword || (s.cfg.Node.Config().API.RequireTOTP && !admin.TOTPEnabled()) {
		deny()
		return
	}
	a := &authCtx{admin: admin, ip: clientIP(r)}
	switch scope {
	case "status":
		s.handleStatus(w, r, a)
	case "traffic":
		s.handleTraffic(w, r, a)
	case "tunnels":
		s.handleTunnelsList(w, r, a)
	default:
		deny()
	}
}
