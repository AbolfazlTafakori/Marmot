package rawip

import "testing"

func TestDesyncOption(t *testing.T) {
	for in, want := range map[string]int{"": 0, "fake-ttl": 4, "fake-ttl=1": 1, "fake-ttl=16": 16, "fake-ttl=8": 8} {
		got, err := desyncOption(map[string]any{"desync": in})
		if in == "" {
			got, err = desyncOption(map[string]any{})
		}
		if err != nil || got != want {
			t.Errorf("desyncOption(%q) = %d,%v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"fake-ttl=0", "fake-ttl=17", "fake-ttl=-1", "ttl", "fake-ttl=x", "reverse"} {
		if _, err := desyncOption(map[string]any{"desync": bad}); err == nil {
			t.Errorf("desyncOption(%q) was accepted", bad)
		}
	}
}
