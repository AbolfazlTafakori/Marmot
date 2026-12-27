package telemetry

import (
	"strings"
	"testing"
)

// A failed webhook or proxy call reports its URL, whose path or user info is
// often the credential.
func TestScrubKeepsOnlyTheHostOfURLs(t *testing.T) {
	h := &LogHub{}
	for _, s := range []string{
		`Post "https://hooks.example.com/services/T000/B000/SECRET": dial tcp: timeout`,
		`Post "https://user:SECRET@hooks.example.com/x": timeout`,
		`Post "https://hooks.example.com?token=SECRET": timeout`,
		`proxyconnect tcp: socks5://user:SECRET@hooks.example.com:1080`,
	} {
		got := h.Scrub(s)
		if strings.Contains(got, "SECRET") || !strings.Contains(got, "hooks.example.com") {
			t.Errorf("%s\n=> %s", s, got)
		}
	}
	if s := `Get "https://api.example.com": EOF`; h.Scrub(s) != s {
		t.Error("a bare host is not secret:", h.Scrub(s))
	}
}
