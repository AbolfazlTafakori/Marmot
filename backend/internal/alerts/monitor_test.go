package alerts

import (
	"log/slog"
	"strings"

	"net/http"
	"testing"
	"time"

	"marmot/internal/node"
	"marmot/internal/testcert"
)

func TestLocalNoticeLifecycle(t *testing.T) {
	server, calls := server(t, func(string) (int, string) { return http.StatusNoContent, "" })
	dir := t.TempDir()
	src := &fakeSource{}
	src.c.Node.ID = "test"
	src.c.Alerts.WebhookURL = server.URL + "/hook"
	var usage *float64
	sample := func() Values { return Values{CPU: usage} }
	now := time.Now()
	m := NewMonitor(dir, "test", nil, sample)
	w := watcher{monitor: m, src: src, log: slog.New(slog.DiscardHandler), peers: map[string]*peerState{}}
	w.step(t.Context(), now)
	if len(calls()) != 0 {
		t.Fatal("unexpected default")
	}
	if m.Set(Rules{CPU: Threshold{true, 80, 10}, Quota: true, Certificates: true, Restart: true, Failover: true}) != nil {
		t.Fatal("save")
	}
	step := func(p float64, seconds int) {
		usage = &p
		w.step(t.Context(), now.Add(time.Duration(seconds)*time.Second))
	}
	step(81, 1)
	step(83, 12)
	step(80, 16)
	if len(calls()) != 1 {
		t.Fatal("raise", len(calls()))
	}
	m = NewMonitor(dir, "test", nil, sample)
	w.monitor = m
	step(79, 20)
	usage = nil
	w.step(t.Context(), now.Add(22*time.Second))
	if len(calls()) != 1 {
		t.Fatal("unknown or duplicate")
	}
	step(76, 29)
	if len(calls()) != 2 {
		t.Fatal("recovery")
	}
	m.Restart("web", true, now)
	m.Restart("web", true, now)
	m.Restart("web", false, now)
	m.Switch(node.Event{Type: node.EventFailover, At: now, Data: map[string]any{"tunnel": "web", "to": "exit-1"}})
	step(70, 50)
	if len(calls()) != 5 {
		t.Fatal("retry or transfer", len(calls()))
	}
	m.quota("web", 80, 100, now)
	m.quota("web", 100, 100, now)
	m.quota("web", 0, 100, now)
	if len(m.data.Pending) != 4 {
		t.Fatal("quota")
	}
	pair, _ := testcert.Loopback(t)
	file := pair["cert_file"].(string)
	m.cert("panel", file, now.AddDate(100, 0, 0))
	if len(m.data.Pending) != 5 || m.data.Pending[4].Kind != "certificate.expired" || !strings.Contains(m.data.Pending[4].Text, "UTC") {
		t.Fatal("expiry")
	}
	q := []Notice{{Kind: "restart.failed"}}
	for i := 0; i < 200; i++ {
		q = enqueue(q, Notice{Kind: "cpu.high"})
	}
	if len(q) != maxQueued || q[0].Kind != "restart.failed" {
		t.Fatal("priority")
	}
}

func TestNoticeDetail(t *testing.T) {
	m := NewMonitor(t.TempDir(), "iran-01", nil, nil)
	now := time.Now()
	m.quota("web", 120, 100, now)
	if len(m.data.Pending) != 1 || m.data.Pending[0].Kind != "quota.100" {
		t.Error("quota duplicates", len(m.data.Pending))
	}
	for _, v := range []string{"iran-01", "120", "100", "quota"} {
		if !strings.Contains(m.data.Pending[0].Text, v) {
			t.Errorf("missing %s", v)
		}
	}
	m.data.Pending = nil
	m.data.Rules.Failover = true
	m.Switch(node.Event{Type: node.EventFailover, At: now, Data: map[string]any{"tunnel": "web", "from": "a-01", "to": "b-02"}})
	if text := m.data.Pending[0].Text; !strings.Contains(text, "a-01") || !strings.Contains(text, "b-02") || strings.Contains(text, "failover.backup") {
		t.Error("failover details")
	}
}
