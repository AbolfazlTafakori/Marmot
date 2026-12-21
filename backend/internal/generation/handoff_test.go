package generation

import (
	"strings"
	"testing"
	"time"

	"marmot/internal/handoff"
)

func TestEntryGraceAndReservation(t *testing.T) {
	token := strings.Repeat("a", 26)
	r := &relay{spec: handoff.Spec{Token: token}}
	s := supervisor{relay: r, paused: true}
	s.checkDrain() // No reservation before durable commit.
	if s.change(request{Action: "commit-handoff", Token: strings.Repeat("b", 26)}) || r.committed {
		t.Fatal("wrong transaction armed removal")
	}
	if !s.change(request{Action: "commit-handoff", Token: token}) || !r.committed {
		t.Fatal("missing commit")
	}
	now := time.Now()
	r.until = now.Add(grace)
	idle := request{Action: "idle", Token: token}
	if !r.accepting(now) || r.accepting(r.until) || s.change(idle) {
		t.Fatal("incorrect grace boundary")
	}
	r.until = now.Add(-time.Second)
	r.active.Store(1)
	if s.change(idle) {
		t.Fatal("detached with forwarded connection")
	}
	if _, err := r.open(t.Context(), nil); err == nil {
		t.Fatal("opened after expiry")
	}
	if !s.stopRelay("unrelated") || s.relay != r || !s.paused {
		t.Fatal("stale rollback unpaused entry")
	}
}

func TestRelayRejectsInvalidTrust(t *testing.T) {
	s := supervisor{entry: true}
	spec := handoff.Spec{Token: strings.Repeat("b", 26), Listen: "192.0.2.3:8000"}
	if s.setupRelay(spec, false) == nil || s.relay != nil || s.paused {
		t.Fatal("invalid credentials changed admission")
	}
}
