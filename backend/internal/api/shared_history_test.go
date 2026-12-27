package api

import (
	"os"
	"testing"

	"marmot/internal/config"
)

// Uncommitted shared changes must not push the owner's revisions out of the
// bounded rollback history.
func TestSharedTrialsKeepOwnerHistory(t *testing.T) {
	a, b, _, p, _ := sharedFixtures(t)
	key := config.FormatPublicKey(a.node.PublicKey())
	for _, level := range []string{"debug", "warn", "error"} {
		if _, _, err := b.srv.mutateConfig(func(c *config.Config) error { c.Telemetry.LogLevel = level; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := os.ReadDir(b.srv.historyDir())
	o := sharedOwner{"iran-01", key, true}
	p.Role = "exit"
	for i := range maxConfigHistory + 3 {
		p.Port = 20000 + uint16(i)
		token := randomToken(24)
		if r := b.srv.sharedStep(o, sharedMsg{Action: "preview", Token: token, Spec: p}); r.Code != "preview" {
			t.Fatal(i, r.Code)
		}
		if r := b.srv.sharedStep(o, sharedMsg{Action: "prepare", Token: token}); r.Code != "prepared" {
			t.Fatal(i, r.Code)
		}
		if r := b.srv.sharedStep(o, sharedMsg{Action: "abort", Token: token}); r.Code != "reverted" {
			t.Fatal(i, r.Code)
		}
	}
	for _, e := range before {
		if _, err := os.Stat(b.srv.historyDir() + "/" + e.Name()); err != nil {
			t.Errorf("revision %s is gone", e.Name())
		}
	}
}
