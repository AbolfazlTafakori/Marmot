package alerts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/node"
)

func TestPanelIncidentRetention(t *testing.T) {
	dir := t.TempDir()
	m := NewMonitor(dir, "node", nil, nil)
	threshold := Threshold{Enabled: true, Percent: 20, Seconds: 1}
	rules := Rules{Loss: threshold, Quota: true, Certificates: true, Failover: true, Restart: true}
	m.data.State["cpu.high.local"] = incident{Active: true}
	m.data.State["ram.high.local"] = incident{Active: true}
	m.data.State["disk.high.local"] = incident{Active: true}
	m.data.State["unknown"] = incident{Active: true}
	for _, k := range []string{"quota.high", "certificate.expiry", "failover.backup", "restart.failed", "loss.high", "cpu.high"} {
		m.data.Pending = append(m.data.Pending, Notice{Kind: k})
	}
	if err := m.Set(rules); err != nil || len(m.data.State) != 0 || len(m.data.Pending) != 5 {
		t.Fatal(err)
	}
	p := node.PeerStatus{Sessions: []node.SessionStatus{{Paths: []node.PathStatus{{Scored: true, Loss: 0.25}, {Scored: true, Loss: 0.125}}}}}
	state := node.Status{Peers: []node.PeerStatus{p}}
	var c config.Config
	c.API.TLSCert = filepath.Join(dir, "missing")
	c.TransportListen = []config.TransportListen{{Options: map[string]any{"cert_file": m.file}}}
	now := time.Now()
	m.sample(&c, state, now)
	m.sample(&c, state, now.Add(2*time.Second))
	if _, values := m.Read(); values.Loss == nil || *values.Loss != 25 {
		t.Fatal("not worst path")
	}
	raw, err := os.ReadFile(m.file)
	if err != nil || !ValidSnapshot(raw) {
		t.Fatal("snapshot", err)
	}
	if m.Set(Rules{CPU: Threshold{Enabled: true}}) == nil {
		t.Fatal("invalid threshold")
	}
	bad, err := json.Marshal(saved{Rules: Rules{RAM: Threshold{Enabled: true}}, State: map[string]incident{}})
	if err != nil || ValidSnapshot(bad) {
		t.Fatal("invalid persisted threshold")
	}
	m.file = dir
	if m.Set(Rules{}) == nil {
		t.Fatal("directory accepted as storage file")
	}
	if got, _ := m.Read(); got != rules {
		t.Fatal("write failure changed live rules")
	}
}
