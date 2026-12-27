package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"marmot/internal/store"
)

// Session cookie and lifetime: a session ends after sessionIdle without
// use; each use within the second half of that pushes the end back.
const (
	sessionCookie = "marmot_session"
	csrfHeader    = "X-CSRF-Token"
	sessionIdle   = 12 * time.Hour
	maxBodyBytes  = 1 << 20
)

// authCtx is the authenticated caller of a request.
type authCtx struct {
	admin   *store.Admin
	session *store.AuthSession
	ip      string
}

var roleRank = map[store.Role]int{store.RoleViewer: 1, store.RoleOperator: 2, store.RoleOwner: 3}

func clientIP(r *http.Request) string {
	if ap, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		return ap.Addr().Unmap().String()
	}
	return r.RemoteAddr
}

func tokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// authenticate loads the session from its cookie, enforces the role, CSRF
// token, forced first-login password change, and TOTP enrollment policy.
func (s *Server) authenticate(min store.Role, allowDuringSetup bool, h handlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil || c.Value == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized", "log in first")
			return
		}
		hash := tokenHash(c.Value)
		sess, err := s.cfg.Store.SessionByToken(r.Context(), hash)
		if err != nil {
			s.internalUnless(w, err, store.ErrNotFound, http.StatusUnauthorized, "unauthorized", "session expired")
			return
		}
		admin, err := s.cfg.Store.AdminByID(r.Context(), sess.AdminID)
		if err != nil {
			s.internalUnless(w, err, store.ErrNotFound, http.StatusUnauthorized, "unauthorized", "session expired")
			return
		}
		if !safeMethod(r.Method) {
			got := r.Header.Get(csrfHeader)
			if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(sess.CSRF)) != 1 {
				writeError(w, http.StatusForbidden, "csrf", "missing or wrong "+csrfHeader+" header")
				return
			}
		}
		if roleRank[admin.Role] < roleRank[min] {
			writeError(w, http.StatusForbidden, "forbidden", "your role is not allowed to do this")
			return
		}
		if !allowDuringSetup {
			if admin.MustChangePassword {
				writeError(w, http.StatusForbidden, "password_change_required", "you must change your temporary password before continuing")
				return
			}
			if s.cfg.Node.Config().API.RequireTOTP && !admin.TOTPEnabled() {
				writeError(w, http.StatusForbidden, "totp_setup_required", "two-factor authentication is required by server policy")
				return
			}
		}
		if until := s.now().Add(sessionIdle); until.Sub(sess.ExpiresAt) > sessionIdle/2 {
			_ = s.cfg.Store.ExtendSession(r.Context(), hash, until)
		}
		h(w, r, &authCtx{admin: admin, session: sess, ip: clientIP(r)})
	})
}

func (s *Server) normalizedBasePath() string {
	bp := strings.TrimSpace(s.cfg.Node.Config().API.BasePath)
	if bp == "" || bp == "/" {
		return ""
	}
	return "/" + strings.Trim(bp, "/")
}

// basePathGate hides the panel behind api.base_path when configured: probes to
// any path outside base_path receive a personalized nginx 404 decoy with zero
// Marmot headers, while requests under base_path have the prefix stripped.
func (s *Server) basePathGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := s.normalizedBasePath()
		if base == "" {
			next.ServeHTTP(w, r)
			return
		}
		p := r.URL.Path
		if p == base {
			http.Redirect(w, r, base+"/", http.StatusMovedPermanently)
			return
		}
		if !strings.HasPrefix(p, base+"/") {
			s.decoy.ServeHTTP(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = strings.TrimPrefix(p, base)
		if r2.URL.RawPath != "" {
			r2.URL.RawPath = strings.TrimPrefix(r2.URL.RawPath, base)
		}
		next.ServeHTTP(w, r2)
	})
}

// headIsRead hands an API HEAD request to its handler as the GET it stands
// for. The mux already routes it by the GET pattern, with that route's role
// and without a CSRF token, so no handler may mistake it for a change. The
// server still drops the body of the reply.
func headIsRead(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && strings.HasPrefix(r.URL.Path, "/api/") {
			r = r.Clone(r.Context())
			r.Method = http.MethodGet
		}
		next.ServeHTTP(w, r)
	})
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// allowIPs rejects clients outside api.allow_ips (empty = everyone). The
// list is read per request, so a reload applies at once.
func (s *Server) allowIPs(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allow := s.cfg.Node.Config().API.AllowIPs
		if len(allow) > 0 && !ipAllowed(clientIP(r), allow) && !s.ownReadyz(r) {
			writeError(w, http.StatusForbidden, "forbidden", "address not allowed")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// fromThisHost reports whether the client is the server itself: over
// loopback, or over the address the panel is bound to, which is what a local
// connection to a public address uses as its source.
func fromThisHost(r *http.Request) bool {
	client, err := netip.ParseAddr(clientIP(r))
	if err != nil {
		return false
	}
	if client.IsLoopback() {
		return true
	}
	local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return false
	}
	ap, err := netip.ParseAddrPort(local.String())
	return err == nil && ap.Addr().Unmap().WithZone("") == client.WithZone("")
}

// ownReadyz lets the updater and the container health check see readiness
// whatever the access policy says. Behind the allow list a healthy new
// version would look broken and be rolled back.
func (s *Server) ownReadyz(r *http.Request) bool {
	return safeMethod(r.Method) && r.URL.Path == s.normalizedBasePath()+"/readyz" && fromThisHost(r)
}

func ipAllowed(ip string, allow []string) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	for _, a := range allow {
		if p, err := netip.ParsePrefix(a); err == nil && p.Contains(addr) {
			return true
		}
		if x, err := netip.ParseAddr(a); err == nil && x.Unmap() == addr {
			return true
		}
	}
	return false
}

// securityHeaders sets headers that keep the panel from being framed,
// sniffed, or made to load foreign scripts.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; connect-src 'self'; img-src 'self' data:; "+
			"style-src 'self' 'unsafe-inline'; font-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// ifMatch is the revision a change is based on. Clients may send it bare or
// as the quoted ETag they received.
func ifMatch(r *http.Request) string {
	return strings.Trim(strings.TrimSpace(r.Header.Get("If-Match")), "\"")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, errorView{Code: code, Message: msg})
}

// internalUnless answers with status/code when err is want, and with 500
// otherwise (logging the cause).
func (s *Server) internalUnless(w http.ResponseWriter, err, want error, status int, code, msg string) {
	if errors.Is(err, want) {
		writeError(w, status, code, msg)
		return
	}
	s.internal(w, err)
}

func (s *Server) internal(w http.ResponseWriter, err error) {
	s.log.Error("api internal error", "err", err)
	writeError(w, http.StatusInternalServerError, "internal", "internal error")
}

// decodeJSON reads a JSON body of at most maxBodyBytes into v.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

// audit records an action; a failure to record is logged, never fatal.
func (s *Server) audit(r *http.Request, a *authCtx, action, target string) {
	admin, ip := "-", clientIP(r)
	if a != nil {
		admin = a.admin.Username
	}
	if err := s.cfg.Store.AddAudit(r.Context(), store.AuditEntry{Admin: admin, Action: action, Target: target, SourceIP: ip}); err != nil {
		s.log.Warn("audit write failed", "action", action, "err", err)
	}
}
