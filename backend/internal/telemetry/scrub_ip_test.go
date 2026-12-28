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
		// The first group runs into a word, or into an escaped line break.
		"peer_2001:db8:1:2:3:4:5:55":    "peer_2001:db8:1:2:3:4:5:0/112",
		"node2001:db8:1:2:3:4:5:55: up": "node2001:db8:1:2:3:4:5:0/112: up",
		`dial\n2001:db8:1:2:3:4:5:55`:   `dial\n2001:db8:1:2:3:4:5:0/112`,
		"addrfd00:db8:1:2:3:4:5:55":     "addrfd00:db8:1:2:3:4:5:0/112",
		"peer_2001:db8::5":              "peer_2001:db8::5",
		// Ports and words after a full stop
		"2001:db8:1:2::55.443":             "2001:db8:1:2::/112.443",
		"lost 2001:db8:1:2::55.3 tries":    "lost 2001:db8:1:2::/112.3 tries",
		"2001:db8:1:2:3:4:5:55.443: reset": "2001:db8:1:2:3:4:5:0/112.443: reset",
		"::ffff:10.1.1.6.443":              "::ffff:10.1.1.….443",
		"listen :::443":                    "listen :::443",
		"listen tcp :::443: in use":        "listen tcp :::443: in use",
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
		"std::add failed":             "std::add failed",
		"at 12:34:56.789":             "at 12:34:56.789",
		"ratio 1:2:3":                 "ratio 1:2:3",
	} {
		if got := h.Scrub(in); got != want {
			t.Errorf("Scrub(%q) = %q, want %q", in, got, want)
		}
	}
}
