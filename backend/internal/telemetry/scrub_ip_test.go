package telemetry

import "testing"

// Addresses in error text come with punctuation around them; times, MAC
// addresses and names with colons must stay readable.
func TestScrubMasksAddressesAmongPunctuation(t *testing.T) {
	h := &LogHub{}
	h.SetNodeIPs([]string{"2001:db8::5", "10.1.1.5"})
	for in, want := range map[string]string{
		// IPv6
		"2001:db8:1:2::55":                   "2001:db8:1:2::/112",
		"dial 2001:db8:1:2::55: refused":     "dial 2001:db8:1:2::/112: refused",
		"no route to 2001:db8:1:2::55.":      "no route to 2001:db8:1:2::/112.",
		"no route to 2001:db8:1:2::55...":    "no route to 2001:db8:1:2::/112...",
		"peer:2001:db8:1:2::55":              "peer:2001:db8:1:2::/112",
		"peer:2001:db8:1:2::55: reset":       "peer:2001:db8:1:2::/112: reset",
		"node:2001:db8:1:2:3:4:5:55 is down": "node:2001:db8:1:2:3:4:5:0/112 is down",
		"err:peer:2001:db8:1:2::55.":         "err:peer:2001:db8:1:2::/112.",
		"from=2001:db8:1:2::55, port":        "from=2001:db8:1:2::/112, port",
		"[2001:db8:1:2::55]:443":             "[2001:db8:1:2::/112]:443",
		"peer:::1: refused":                  "peer:::/112: refused",
		"2001:db8:1:2::: refused":            "2001:db8:1:2::/112: refused",
		"via ::ffff:10.1.1.6: timeout":       "via 10.1.1.…: timeout",
		// IPv4
		"peer:10.1.1.6":                 "peer:10.1.1.…",
		"peer:10.1.1.6:443: reset":      "peer:10.1.1.…:443: reset",
		"10.1.1.6:443:10.2.2.7:80 gone": "10.1.1.…:443:10.2.2.…:80 gone",
		"lost 10.1.1.6.":                "lost 10.1.1.….",
		// Configured node addresses stay
		"dial 2001:db8::5: refused": "dial 2001:db8::5: refused",
		"peer:2001:db8::5.":         "peer:2001:db8::5.",
		"peer:10.1.1.5:443":         "peer:10.1.1.5:443",
		// Not addresses
		"at 12:34:56":                 "at 12:34:56",
		"at 12:34:56: done.":          "at 12:34:56: done.",
		"started 2026-01-02T12:34:56": "started 2026-01-02T12:34:56",
		"took 1:02:03.500":            "took 1:02:03.500",
		"mac aa:bb:cc:dd:ee:ff down":  "mac aa:bb:cc:dd:ee:ff down",
		"mac aa:bb:cc:dd:ee:ff.":      "mac aa:bb:cc:dd:ee:ff.",
		"mac:aa:bb:cc:dd:ee:ff":       "mac:aa:bb:cc:dd:ee:ff",
		"std::vector":                 "std::vector",
		"ratio 1:2:3":                 "ratio 1:2:3",
	} {
		if got := h.Scrub(in); got != want {
			t.Errorf("Scrub(%q) = %q, want %q", in, got, want)
		}
	}
}
