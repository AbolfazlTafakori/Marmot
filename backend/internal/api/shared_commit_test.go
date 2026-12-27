package api

import (
	"bytes"
	"testing"
	"time"
)

// The peer applied the commit but its answer was lost. Reverting only this
// side would leave the pair different for good.
func TestLostCommitReplyKeepsBothSides(t *testing.T) {
	a, b, o, p, _ := sharedFixtures(t)
	a.srv.shared.settle = time.Second
	r, status := a.srv.sharedRun(t.Context(), o, sharedMsg{Action: "preview", Spec: p})
	if status != 200 {
		t.Fatal(r)
	}
	b.node.SetSharedHandler(func(id, key string, raw []byte) []byte {
		out := b.srv.sharedIncoming(id, key, raw)
		if bytes.Contains(raw, []byte(`"commit"`)) {
			return []byte("lost")
		}
		return out
	})
	r, status = a.srv.sharedRun(t.Context(), o, sharedMsg{Action: "apply", Token: r.Token})
	b.node.SetSharedHandler(b.srv.sharedIncoming)
	if status != 200 || r.Local.Code != "committed" || r.Remote.Code != "committed" {
		t.Errorf("status %d, %+v", status, r)
	}
	if x, y := len(a.node.Config().Tunnels), len(b.node.Config().Tunnels); x != 1 || y != 1 {
		t.Errorf("tunnels: local %d, remote %d", x, y)
	}
	p.Op = "delete"
	if r, status = a.srv.sharedRun(t.Context(), o, sharedMsg{Action: "preview", Spec: p}); status != 200 {
		t.Errorf("the tunnel can no longer be managed: %+v", r)
	}
}
