package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// A peer's server sends these bytes. What is accepted must be one bounded,
// known message that survives being sent on.
func FuzzSharedDecode(f *testing.F) {
	for _, s := range []string{`{"action":"probe"}`, `{"action":"probe"} {}`, `{"action":"probe","x":1}`, `{"action":"preview","spec":{"op":"create","id":"a","port":443}}`, "null", "[]", ""} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		var m, again sharedMsg
		if !sharedDecode(raw, &m) {
			return
		}
		if len(raw) > 8192 {
			t.Fatal("oversized message accepted")
		}
		out, err := json.Marshal(m)
		if err != nil || !sharedDecode(out, &again) || again != m {
			t.Fatalf("%q does not survive: %v %+v", raw, err, again)
		}
		if m.Spec.valid() && (m.Spec.Port == 0 || m.Spec.Target == 0 && m.Spec.Op != "delete") {
			t.Fatalf("valid spec without a port: %+v", m.Spec)
		}
	})
}

func FuzzIfMatch(f *testing.F) {
	for _, s := range []string{`"abc"`, "abc", ` "abc" `, `W/"abc"`, `"`, ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, h string) {
		got := ifMatch(&http.Request{Header: http.Header{"If-Match": {h}}})
		if strings.HasPrefix(got, `"`) || strings.HasSuffix(got, `"`) || len(got) > len(h) {
			t.Fatalf("%q read as %q", h, got)
		}
	})
}
