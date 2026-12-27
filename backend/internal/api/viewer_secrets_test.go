package api

import (
	"strings"
	"testing"

	"marmot/internal/config"
	"marmot/internal/store"
)

// Webhook addresses and proxies carry credentials, and GET /alerts asks for
// operator. The configuration document must not hand them to a viewer.
func TestViewerConfigHidesNotificationSecrets(t *testing.T) {
	f := newFixture(t)
	if _, _, err := f.srv.mutateConfig(func(c *config.Config) error {
		c.Alerts.WebhookURL = "https://hooks.example.com/services/ALERTPATH"
		c.Alerts.Proxy = "socks5://user:ALERTPROXY@127.0.0.1:1080"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.addAdmin("reader", ownerPassword, store.RoleViewer)
	f.addAdmin("op", ownerPassword, store.RoleOperator)
	var seen, full configDocument
	f.login("reader", ownerPassword).do("GET", "/api/v1/config", nil, &seen)
	f.login("op", ownerPassword).do("GET", "/api/v1/config", nil, &full)
	for _, secret := range []string{"ALERTPATH", "ALERTPROXY"} {
		if strings.Contains(seen.TOML, secret) {
			t.Errorf("viewer reads %s", secret)
		}
		if !strings.Contains(full.TOML, secret) {
			t.Errorf("operator lost %s", secret)
		}
	}
	if !seen.Redacted || seen.TOML == "" {
		t.Error("viewer lost the redacted document")
	}
}

func TestViewerDocumentStripsFailoverSecrets(t *testing.T) {
	c := &config.Config{EntryFailover: []config.EntryFailover{{Name: "a.example.com", WebhookURL: "https://h.example.com/HOOK", Proxy: "http://u:PASS@p.example.com:1"}}}
	hideNotificationSecrets(c)
	if e := c.EntryFailover[0]; e.WebhookURL != "" || e.Proxy != "" || e.Name == "" {
		t.Fatal(e)
	}
}
