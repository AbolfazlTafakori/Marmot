package scheduler

import (
	"testing"
	"time"
)

func TestPreviewAndReserveRecovery(t *testing.T) {
	now := time.Unix(100, 0)
	h := NewServiceHealthTracker(ServiceHealthConfig{Now: func() time.Time { return now }, BaseCooldown: time.Second})
	key := ServiceKey{TunnelID: "t", PeerID: "p", Service: "dns"}
	h.RecordFailure(key, true)
	if ok, _ := h.Reserve(key); ok {
		t.Fatal("cooldown ignored")
	}
	now = now.Add(2 * time.Second)
	for range 100 {
		if ok, _, _ := h.Preview(key); !ok {
			t.Fatal("ranking consumed a recovery probe")
		}
	}
	ok, release := h.Reserve(key)
	if !ok || release == nil {
		t.Fatal("missing recovery slot")
	}
	if allowed, _ := h.Reserve(key); allowed {
		t.Fatal("probe limit exceeded")
	}
	release()
	ok, old := h.Reserve(key)
	if !ok || old == nil {
		t.Fatal("canceled slot not restored")
	}
	release()
	if allowed, _ := h.Reserve(key); allowed {
		t.Fatal("double release")
	}
	h.RecordFailure(key, true)
	now = now.Add(3 * time.Second)
	ok, current := h.Reserve(key)
	if !ok || current == nil {
		t.Fatal("second recovery blocked")
	}
	old()
	if allowed, _ := h.Reserve(key); allowed {
		t.Fatal("old attempt released new probe")
	}
	h.RecordSuccess(key)
	if ok, factor, unknown := h.Preview(key); !ok || factor != 1 || unknown {
		t.Fatal("service not restored")
	}
}
