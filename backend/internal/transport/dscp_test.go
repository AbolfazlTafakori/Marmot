package transport

import (
	"syscall"
	"testing"
)

func TestParseDSCP(t *testing.T) {
	for s, want := range map[string]int{"ef": 46, "cs6": 48, "af41": 34, "0": 0, "63": 63, "le": 1} {
		if v, ok := ParseDSCP(s); !ok || v != want {
			t.Errorf("ParseDSCP(%q) = %d,%v; want %d", s, v, ok, want)
		}
	}
	for _, bad := range []string{"", "cs9", "64", "-1", "ff", "gaming"} {
		if _, ok := ParseDSCP(bad); ok {
			t.Errorf("ParseDSCP(%q) accepted", bad)
		}
	}
}

func TestChainControl(t *testing.T) {
	if ChainControl(nil, nil) != nil {
		t.Fatal("two nil hooks must chain to nil")
	}
	a := func(string, string, syscall.RawConn) error { return nil }
	if ChainControl(a, nil) == nil || ChainControl(nil, a) == nil {
		t.Fatal("chaining with one nil hook should keep the other")
	}
}
