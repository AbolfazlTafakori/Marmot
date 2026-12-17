package api

import (
	"bytes"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// staticHandler serves the built panel from api.web_root when configured, or
// from the embedded single-binary WebFS fallback. Paths that are not files get
// index.html (with any active api.base_path injected into relative asset URLs
// and window.__MARMOT_BASE__ via boot.js) so client-side routes survive reload.
func (s *Server) staticHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		root := s.cfg.Node.Config().API.WebRoot
		if root == "" && s.cfg.WebFS == nil {
			writeError(w, http.StatusNotFound, "not_found", "the panel is not installed (api.web_root is empty)")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "")
			return
		}
		base := s.normalizedBasePath()
		clean := path.Clean("/" + r.URL.Path)

		if clean == "/boot.js" {
			s.serveBootJS(w, r, root, base)
			return
		}

		if root != "" {
			file := filepath.Join(root, filepath.FromSlash(clean))
			if st, err := os.Stat(file); err == nil && !st.IsDir() { //nolint:gosec // clean is rooted
				if clean == "/index.html" {
					s.serveDiskIndex(w, r, filepath.Join(root, "index.html"), base)
					return
				}
				if strings.HasPrefix(clean, "/assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				http.ServeFile(w, r, file) //nolint:gosec // clean stays under root
				return
			}
			if path.Ext(clean) != "" {
				http.NotFound(w, r)
				return
			}
			s.serveDiskIndex(w, r, filepath.Join(root, "index.html"), base)
			return
		}

		s.serveEmbedded(w, r, clean, base)
	})
}

func (s *Server) serveBootJS(w http.ResponseWriter, r *http.Request, root, base string) {
	var raw []byte
	if root != "" {
		raw, _ = os.ReadFile(filepath.Join(root, "boot.js"))
	} else if s.cfg.WebFS != nil {
		raw, _ = fs.ReadFile(s.cfg.WebFS, "boot.js")
	}
	prefix := "window.__MARMOT_BASE__=" + quoteJS(base) + ";\n"
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = io.WriteString(w, prefix)
	_, _ = w.Write(raw)
}

func (s *Server) serveDiskIndex(w http.ResponseWriter, r *http.Request, indexPath, base string) {
	w.Header().Set("Cache-Control", "no-cache")
	if base == "" {
		http.ServeFile(w, r, indexPath)
		return
	}
	raw, err := os.ReadFile(indexPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	writeRewrittenIndex(w, r, raw, base)
}

func (s *Server) serveEmbedded(w http.ResponseWriter, r *http.Request, clean, base string) {
	rel := strings.TrimPrefix(clean, "/")
	if rel != "" && rel != "index.html" {
		if st, err := fs.Stat(s.cfg.WebFS, rel); err == nil && !st.IsDir() {
			data, err := fs.ReadFile(s.cfg.WebFS, rel)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			if strings.HasPrefix(clean, "/assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			if ct := mime.TypeByExtension(path.Ext(rel)); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			http.ServeContent(w, r, path.Base(rel), st.ModTime(), bytes.NewReader(data))
			return
		}
		if path.Ext(clean) != "" {
			http.NotFound(w, r)
			return
		}
	}
	raw, err := fs.ReadFile(s.cfg.WebFS, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	writeRewrittenIndex(w, r, raw, base)
}

func writeRewrittenIndex(w http.ResponseWriter, r *http.Request, raw []byte, base string) {
	if base != "" {
		raw = bytes.ReplaceAll(raw, []byte(`src="/`), []byte(`src="`+base+`/`))
		raw = bytes.ReplaceAll(raw, []byte(`href="/`), []byte(`href="`+base+`/`))
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = w.Write(raw)
}

func quoteJS(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteByte(s[i])
		case '<':
			b.WriteString(`\u003c`)
		default:
			b.WriteByte(s[i])
		}
	}
	b.WriteByte('"')
	return b.String()
}
