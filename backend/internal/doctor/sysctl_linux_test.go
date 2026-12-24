package doctor

import "testing"

// A host already tuned higher must not be tuned down.
func TestSysctlFloor(t *testing.T) {
	floor, exact := sysctlSpec{want: "16384", min: true}, sysctlSpec{want: "1"}
	for v, want := range map[string]bool{"4096": false, "16384": true, "65535": true, "x": false} {
		if floor.satisfied(v) != want {
			t.Errorf("floor %q", v)
		}
	}
	if exact.satisfied("2") || !exact.satisfied("1") {
		t.Error("exact value")
	}
}
