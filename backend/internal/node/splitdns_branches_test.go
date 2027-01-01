package node

import (
	"log/slog"
	"net/netip"
	"testing"
)

func TestExtractDNSQNameRejectsMalformedQueries(t *testing.T) {
	header := func(questions byte) []byte { return []byte{0, 1, 1, 0, 0, questions, 0, 0, 0, 0, 0, 0} }
	name := func(b ...byte) []byte { return append(header(1), b...) }
	for label, tc := range map[string]struct {
		in   []byte
		want string
	}{
		"short":       {[]byte{1, 2, 3}, ""},
		"no question": {header(0), ""},
		"compressed":  {name(0xc0, 0x0c), ""},
		"truncated":   {name(9, 'a'), ""},
		"unended":     {name(1, 'a'), ""},
		"name":        {name(2, 'i', 'r', 0), "ir"},
	} {
		if got := extractDNSQName(tc.in); got != tc.want {
			t.Fatalf("%s: %q", label, got)
		}
	}
}

func TestSplitRoutingIgnoresEmptyInput(t *testing.T) {
	sr := splitRouting{directDomains: []string{"ir"}, directCIDRs: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}
	if sr.isDirectDomain(" . ") || sr.isDirectIP(netip.Addr{}) {
		t.Fatal("nothing is direct")
	}
}

func TestSplitDNSListener(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	first, err := startSplitDNS(&Node{}, "t", netip.MustParseAddrPort("127.0.0.1:0"), splitRouting{}, log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	if first.Addr().Port() == 0 {
		t.Fatal("no bound port")
	}
	if _, err := startSplitDNS(&Node{}, "t", first.Addr(), splitRouting{}, log); err == nil {
		t.Fatal("bound a port in use")
	}
}
