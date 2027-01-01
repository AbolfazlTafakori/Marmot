package telemetry

import (
	"strings"
	"testing"
)

// Whatever surrounds them, a full user address and the secret of a URL or a
// token must not come through, and the scrubber must not fail on any text.
func FuzzScrubHidesSecrets(f *testing.F) {
	for _, s := range []string{"", "peer=", "dial tcp ", `Post "`, "(", "\n", "error: "} {
		f.Add(s, s)
	}
	h := &LogHub{}
	f.Fuzz(func(t *testing.T, before, after string) {
		if len(before)+len(after) > 2000 {
			return
		}
		for _, secret := range []string{"https://h.example.com/SECRETPATH", "mm_SECRETTOKEN0123456789", "198.51.100.77", "2001:db8:1:2:3:4:5:55"} {
			out := h.Scrub(before + " " + secret + " " + after)
			for _, leak := range []string{"SECRETPATH", "SECRETTOKEN", "198.51.100.77", "2001:db8:1:2:3:4:5:55"} {
				if strings.Contains(out, leak) && !strings.Contains(before+after, leak) {
					t.Fatalf("%q leaks %s from %q", out, leak, secret)
				}
			}
		}
	})
}
