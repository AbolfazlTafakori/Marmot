package api

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"strings"
	"time"

	"marmot/internal/config"
	"marmot/internal/store"
)

func (s *Server) securityInfo(w http.ResponseWriter, r *http.Request, a *authCtx, out map[string]any) bool {
	addr, _ := netip.ParseAddr(clientIP(r))
	out["remoteIP"] = addr.String()
	out["loopback"] = addr.IsLoopback()
	out["enrolled"] = a.admin.TOTPEnabled()
	admins, err := s.cfg.Store.ListAdmins(r.Context())
	if err != nil {
		s.internal(w, err)
		return false
	}
	missing := []string{}
	for _, user := range admins {
		if user.ID != a.admin.ID && !user.TOTPEnabled() {
			missing = append(missing, user.Username)
		}
	}
	out["missing"] = missing
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if !s.accessDeadline.IsZero() {
		out["pendingUntil"] = s.accessDeadline.UTC().Format(time.RFC3339Nano)
	}
	return true
}
func checkAccess(r *http.Request, a *authCtx, old, next *config.Config, previews ...map[string]any) error {
	x, y := old.API, next.API
	if a.admin.Role != store.RoleOwner {
		for _, c := range []struct {
			name      string
			prev, cur any
		}{{"api", x, y}, {"alerts", old.Alerts, next.Alerts}, {"entry_failover", old.EntryFailover, next.EntryFailover}} {
			if !reflect.DeepEqual(c.prev, c.cur) {
				return &apiError{403, "owner_required", c.name + " requires owner access"}
			}
		}
	}
	if reflect.DeepEqual(x, y) {
		return nil
	}
	if len(y.AllowIPs) > 0 && !ipAllowed(clientIP(r), y.AllowIPs) {
		return badSetting("allow_ips excludes the current connection")
	}
	if x.BasePath != y.BasePath {
		if strings.ContainsAny(y.BasePath, "\\%;\t\r\n") {
			return badSetting("invalid panel path")
		}
		for _, part := range strings.Split(y.BasePath, "/") {
			if part == "." || part == ".." {
				return badSetting("invalid panel path")
			}
		}
	}
	if y.RequireTOTP && !a.admin.TOTPEnabled() {
		return badSetting("enable TOTP in your own account first")
	}
	if x.Listen != y.Listen || x.TLSCert != y.TLSCert || x.TLSKey != y.TLSKey {
		addr, err := netip.ParseAddrPort(y.Listen)
		if err != nil || addr.Port() == 0 {
			return badSetting("listen must be an IP and port")
		}
		if y.TLSCert == "" && !addr.Addr().Unmap().IsLoopback() {
			return badSetting("TLS required for a public panel")
		}
		if y.TLSCert != "" && (x.TLSCert != y.TLSCert || x.TLSKey != y.TLSKey) {
			name, _, err := net.SplitHostPort(r.Host)
			if err != nil {
				name = strings.Trim(r.Host, "[]")
			}
			leaf, err := inspectPair(y.TLSCert, y.TLSKey, true)
			if err != nil {
				return err
			}
			for _, out := range previews {
				names := append([]string{}, leaf.DNSNames...)
				for _, ip := range leaf.IPAddresses {
					names = append(names, ip.String())
				}
				mismatch := leaf.VerifyHostname(name) != nil
				dest := name
				if mismatch {
					dest = ""
					for _, n := range names {
						if !strings.Contains(n, "*") {
							dest = n
							break
						}
					}
				}
				out["hostnameMismatch"] = mismatch
				out["certificateNames"] = names
				if dest != "" {
					out["panelURL"] = "https://" + net.JoinHostPort(dest, fmt.Sprint(addr.Port())) + strings.TrimSuffix(y.BasePath, "/") + "/"
				}
			}
		}
		if y.Listen != x.Listen && !heldByPanel(x.Listen, y.Listen) {
			ln, err := net.Listen("tcp", y.Listen)
			if err != nil {
				return badSetting("panel address unavailable")
			}
			_ = ln.Close()
		}
	}
	return nil
}

// heldByPanel reports whether the running panel itself keeps next from being
// bound: the same port, where one of the two addresses covers the other. The
// restart frees it, so a trial bind would refuse a valid change.
func heldByPanel(running, next string) bool {
	a, err := netip.ParseAddrPort(running)
	if err != nil {
		return false
	}
	b, err := netip.ParseAddrPort(next)
	return err == nil && a.Port() == b.Port() && (a.Addr().IsUnspecified() || b.Addr().IsUnspecified())
}
func accessHint(old, next config.API) string {
	if !accessChanged(old, next) {
		return ""
	}
	return strings.TrimSuffix(next.BasePath, "/") + "/settings"
}
func (s *Server) rawChange(w http.ResponseWriter, r *http.Request, a *authCtx, data []byte, docVersion string, rollback bool) {
	expected := strings.Trim(strings.TrimSpace(r.Header.Get("If-Match")), "\"")
	if expected == "" && !rollback {
		expected = docVersion
	}
	if expected == "" {
		writeError(w, 428, "precondition_required", "If-Match required")
		return
	}
	if !rollback && docVersion != "" && docVersion != expected {
		s.writeConfigError(w, staleSetting())
		return
	}
	var path string
	var moved bool
	change := &fileEdit{preview: rollback && r.URL.Query().Get("preview") == "true"}
	change.patch = func(_ []byte, old *config.Config) ([]byte, error) {
		if rollback {
			return restoreSecretOpts(data, old), nil
		}
		return hydrateECH(data, old), nil
	}
	change.check = func(old, next *config.Config) error {
		moved = strings.TrimSuffix(old.API.BasePath, "/") != strings.TrimSuffix(next.API.BasePath, "/")
		path = accessHint(old.API, next.API)
		return checkAccess(r, a, old, next)
	}
	loaded, warnings, err := s.mutateConfigIfMatch(expected, nil, change)
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	if !change.preview {
		if moved {
			scopedCookie(w, r, loaded.Config.API.BasePath, 60)
		}
		if rollback {
			s.audit(r, a, "config.rollback", docVersion)
		} else {
			s.audit(r, a, "config.update", "marmot.toml")
		}
	}
	out := configDocument{TOML: string(privateView(data)), Version: loaded.Version, Warnings: warnings}
	writeJSON(w, 200, struct {
		configDocument
		Path string `json:"accessPath,omitempty"`
	}{out, path})
}
