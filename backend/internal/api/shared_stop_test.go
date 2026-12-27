package api

import (
	"bytes"
	"testing"
	"time"
)

// A peer's shared operation reloads the node from a goroutine Stop waits for.
func TestStopDuringSharedPrepare(t *testing.T) {
	a, b, o, p, _ := sharedFixtures(t)
	r, status := a.srv.sharedRun(t.Context(), o, sharedMsg{Action: "preview", Spec: p})
	if status != 200 {
		t.Fatal(r)
	}
	entered, stopped := make(chan struct{}), make(chan struct{})
	b.node.SetSharedHandler(func(id, key string, raw []byte) []byte {
		if bytes.Contains(raw, []byte(`"prepare"`)) {
			close(entered)
			time.Sleep(500 * time.Millisecond) // Stop takes the lifecycle lock first
		}
		return b.srv.sharedIncoming(id, key, raw)
	})
	go a.srv.sharedRemote(t.Context(), o, sharedMsg{Action: "prepare", Token: r.Token})
	<-entered
	go func() { _ = b.node.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		panic("Stop and Reload wait for each other")
	}
}
