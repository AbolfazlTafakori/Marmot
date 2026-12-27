package api

import (
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestPanelStylesheetPrefix(t *testing.T) {
	const rules = "@font-face{src:url(/assets/font.woff2)}"
	s := Server{cfg: Config{WebFS: fstest.MapFS{"assets/app.css": {Data: []byte(rules)}}}}
	for base, want := range map[string]string{"": rules, "/ops": "@font-face{src:url(./font.woff2)}"} {
		w := httptest.NewRecorder()
		s.serveEmbedded(w, httptest.NewRequest("GET", "/assets/app.css", nil), "/assets/app.css", base)
		if w.Code != 200 || w.Body.String() != want {
			t.Fatal(base, w.Code, w.Body.String())
		}
	}
	if scopedStylesheet("/assets/sub/app.css", "/ops") || scopedStylesheet("/assets/main.js", "/ops") {
		t.Fatal("unrelated resource")
	}
}

func TestPanelUpgradeRoot(t *testing.T) {
	const legacy = "/usr/share/marmot/web"
	t.Setenv("MARMOT_BUNDLED_PANEL", "1")
	s := Server{}
	if s.panelRoot(legacy) != legacy {
		t.Fatal("missing embedded files")
	}
	s.cfg.WebFS = fstest.MapFS{"boot.js": {Data: []byte("// boot")}}
	if s.panelRoot(legacy) != "" || s.panelRoot("/custom") != "/custom" {
		t.Fatal("unexpected override")
	}
	t.Setenv("MARMOT_BUNDLED_PANEL", "")
	if s.panelRoot(legacy) != legacy {
		t.Fatal("unmanaged directory overridden")
	}
}
