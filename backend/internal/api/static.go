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

// A managed binary upgrade also upgrades the panel. Keep an explicitly
// configured custom directory and never select an incomplete embed.
func (s *Server) panelRoot(root string) string {
	if root == "/usr/share/marmot/web" && os.Getenv("MARMOT_BUNDLED_PANEL") == "1" && s.cfg.WebFS != nil {
		if _, err := fs.Stat(s.cfg.WebFS, "boot.js"); err == nil {
			return ""
		}
	}
	return root
}

// staticHandler serves the built panel from api.web_root when configured, or
// from the embedded single-binary WebFS fallback. Paths that are not files get
// index.html (with any active api.base_path injected into relative asset URLs
// and window.__MARMOT_BASE__ via boot.js) so client-side routes survive reload.
func (s *Server) staticHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		root := s.panelRoot(s.cfg.Node.Config().API.WebRoot)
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
				if scopedStylesheet(clean, base) {
					directory, err := os.OpenRoot(root)
					if err != nil {
						http.NotFound(w, r)
						return
					}
					defer func() { _ = directory.Close() }()
					data, err := directory.ReadFile(filepath.FromSlash(strings.TrimPrefix(clean, "/")))
					if err != nil {
						http.NotFound(w, r)
						return
					}
					http.ServeContent(w, r, path.Base(clean), st.ModTime(), bytes.NewReader(relativeAssets(data)))
					return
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
			if scopedStylesheet(clean, base) {
				data = relativeAssets(data)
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

// Vite places the stylesheet and fonts in the same directory. Resolve its
// root-relative references next to that file when the panel has a prefix.
func scopedStylesheet(clean, base string) bool {
	return base != "" && path.Dir(clean) == "/assets" && path.Ext(clean) == ".css"
}

func relativeAssets(data []byte) []byte {
	return bytes.ReplaceAll(data, []byte("url(/assets/"), []byte("url(./"))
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
