package api

import (
	"testing"
)

// The running panel still holds its port while the new address is checked.
func TestListenMoveOnTheSamePort(t *testing.T) {
	for _, c := range []struct {
		old, next string
		want      bool
	}{
		{"127.0.0.1:7443", "0.0.0.0:7443", true},
		{"0.0.0.0:7443", "127.0.0.1:7443", true},
		{"[::]:7443", "192.0.2.1:7443", true},
		{"127.0.0.1:7443", "0.0.0.0:7444", false},
		{"127.0.0.1:7443", "192.0.2.1:7443", false},
		{"", "0.0.0.0:7443", false},
	} {
		if got := heldByPanel(c.old, c.next); got != c.want {
			t.Errorf("%s -> %s: %v", c.old, c.next, got)
		}
	}
}
