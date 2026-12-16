package doctor

import "testing"

func TestTuneKernelCheckOnly(t *testing.T) {
	changes := TuneKernel(false)
	if len(changes) == 0 {
		t.Fatal("expected at least one sysctl entry")
	}
	for _, c := range changes {
		if c.Key == "" || c.Status == "" {
			t.Fatalf("invalid sysctl entry: %+v", c)
		}
	}
}
