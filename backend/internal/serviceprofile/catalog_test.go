package serviceprofile

import (
	"testing"

	"marmot/internal/tun"
)

func TestUniqueProtocolOwnership(t *testing.T) {
	seen := map[string]bool{}
	for _, f := range families {
		name := "marmot-" + string(f.family) + "@demo"
		for _, mode := range f.modes {
			if seen[mode] || Protocol(name, mode) != f.family {
				t.Fatal(name, mode)
			}
			seen[mode] = true
			for _, other := range families {
				if other.family != f.family && Protocol("marmot-"+string(other.family)+"@demo", mode) != "" {
					t.Fatal("cross-family mode", mode)
				}
			}
		}
	}
	if Protocol("marmot-tun@../bad", "tun") != "" || Protocol("marmot-tun@a", "unknown") != "" {
		t.Fatal("unregistered mode accepted")
	}
}

func TestKernelModesAreKnown(t *testing.T) {
	for _, mode := range KernelModes() {
		if !tun.KernelUnderlay(mode, false) && !tun.KernelUnderlay(mode, true) {
			t.Errorf("%s has no driver", mode)
		}
	}
}
