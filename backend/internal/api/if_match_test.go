package api

import (
	"net/http"
	"testing"

	"marmot/internal/config"
)

// An ETag is quoted; echoing it in If-Match must match.
func TestQuotedIfMatch(t *testing.T) {
	f := newFixture(t)
	raw, rev, err := f.srv.readConfigFile()
	if err != nil || rev != config.Version(raw) {
		t.Fatal(rev, err)
	}
	for _, h := range []string{rev, `"` + rev + `"`} {
		r, _ := http.NewRequest("PUT", "/", nil)
		r.Header.Set("If-Match", h)
		if got := ifMatch(r); got != rev {
			t.Errorf("%s read as %s", h, got)
		}
	}
}
