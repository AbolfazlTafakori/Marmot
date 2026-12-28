package api

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// The name is whatever a stranger typed; it is kept for up to 180 days.
func TestFailedLoginNameIsClipped(t *testing.T) {
	f := newFixture(t)
	name := strings.Repeat("ن", 5000)
	if code := f.anon().do("POST", "/api/v1/auth/login", loginRequest{Username: name, Password: "x"}, nil); code != 401 {
		t.Fatal(code)
	}
	rows, _, err := f.store.ListAudit(t.Context(), 0, 1)
	if err != nil || rows[0].Action != "login.fail" {
		t.Fatal(rows, err)
	}
	if got := rows[0].Target; !utf8.ValidString(got) || got != strings.Repeat("ن", 80) {
		t.Fatalf("stored %d characters", utf8.RuneCountInString(got))
	}
}
