package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/doctor"
	"marmot/internal/store"

	_ "marmot/internal/transport/https"
)

// rawGet returns the body as sent, to check what a view leaves out.
func rawGet(t *testing.T, c *client, path string) string {
	t.Helper()
	var raw json.RawMessage
	if code := c.do(http.MethodGet, path, nil, &raw); code != 200 {
		t.Fatal(path, code)
	}
	return string(raw)
}

func TestAlertsGetReportsSettingsWithoutTheToken(t *testing.T) {
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	f.addAdmin("ops", ownerPassword, store.RoleOperator)
	ops := f.login("ops", ownerPassword)

	var v alertsView
	if code := ops.do("GET", "/api/v1/alerts", nil, &v); code != 200 || v != (alertsView{}) {
		t.Fatalf("unset: %d %+v", code, v)
	}
	const token = "123456:abcdefghijklmnopqrstuvwxyz"
	set := alertsView{TelegramToken: token, TelegramChatID: -100123, TelegramAPI: "https://tg.example.com",
		WebhookURL: "http://127.0.0.1:1/hook", Proxy: "socks5://127.0.0.1:2", AfterSeconds: 90}
	if code := owner.do("PUT", "/api/v1/alerts", set, nil); code != 200 {
		t.Fatal("save", code)
	}
	if code := ops.do("GET", "/api/v1/alerts", nil, &v); code != 200 {
		t.Fatal(code)
	}
	want := set
	want.TelegramToken, want.TelegramTokenSet = "", true
	if v != want {
		t.Fatalf("got %+v want %+v", v, want)
	}
	if body := rawGet(t, ops, "/api/v1/alerts"); strings.Contains(body, token) || strings.Contains(body, ".token") {
		t.Fatal("token or its file in the reply:", body)
	}
}

func TestEntryFailoverGet(t *testing.T) {
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	if body := rawGet(t, owner, "/api/v1/entry-failover"); strings.TrimSpace(body) != `{"records":[]}` {
		t.Fatal("unset:", body)
	}
	id, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if code := owner.do("POST", "/api/v1/peers", map[string]any{
		"id": "ir-main", "publicKey": config.FormatPublicKey(id.PublicKey()), "weight": 1, "ipv4Pool": []string{"198.51.100.20"},
		"endpoints": []map[string]any{{"transport": "tls", "direction": "outbound", "ports": []uint16{9443}}},
	}, nil); code != http.StatusCreated {
		t.Fatal("peer", code)
	}
	rec := entryFailoverRecord{Name: "in.example.com", CloudflareZone: "z1", CloudflareToken: "secret-token", CloudflareAPI: "http://127.0.0.1:1",
		WebhookURL: "http://127.0.0.1:1/hook", AfterSeconds: 20, BackSeconds: 90,
		Entries: []failoverEntryView{{PeerID: "ir-main", Address: "192.0.2.1", CheckPort: 443}, {PeerID: "ir-main", Address: "192.0.2.2"}}}
	if code := owner.do("PUT", "/api/v1/entry-failover", entryFailoverView{Records: []entryFailoverRecord{rec}}, nil); code != 200 {
		t.Fatal("save", code)
	}
	var v entryFailoverView
	if code := owner.do("GET", "/api/v1/entry-failover", nil, &v); code != 200 || len(v.Records) != 1 {
		t.Fatalf("%d %+v", code, v)
	}
	got := v.Records[0]
	if got.Name != rec.Name || got.CloudflareZone != "z1" || !got.CloudflareTokenSet || got.CloudflareToken != "" ||
		got.CloudflareAPI != rec.CloudflareAPI || got.WebhookURL != rec.WebhookURL || got.AfterSeconds != 20 || got.BackSeconds != 90 ||
		len(got.Entries) != 2 || got.Entries[0] != rec.Entries[0] || got.Entries[1] != rec.Entries[1] {
		t.Fatalf("%+v", got)
	}
	if body := rawGet(t, owner, "/api/v1/entry-failover"); strings.Contains(body, "secret-token") || strings.Contains(body, ".token") {
		t.Fatal("token or its file in the reply:", body)
	}
}

func TestCapabilitiesListsPairingListeners(t *testing.T) {
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	if body := rawGet(t, owner, "/api/v1/tunnels/capabilities"); strings.TrimSpace(body) != `{"listeners":[]}` {
		t.Fatal("tls only:", body)
	}
	port := freePort(t)
	if _, _, err := f.srv.mutateConfig(func(c *config.Config) error {
		c.TransportListen = append(c.TransportListen, config.TransportListen{Transport: "http2", Port: port, Options: map[string]any{"tls": false}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if body := rawGet(t, owner, "/api/v1/tunnels/capabilities"); strings.TrimSpace(body) != `{"listeners":["http2"]}` {
		t.Fatal(body)
	}
}

func TestSysctlEndpoints(t *testing.T) {
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	f.addAdmin("viewer", ownerPassword, store.RoleViewer)
	viewer := f.login("viewer", ownerPassword)
	// The real kernel settings of the test machine are never read or written.
	var applied []bool
	f.srv.tuneKernel = func(apply bool) []doctor.SysctlChange {
		applied = append(applied, apply)
		return []doctor.SysctlChange{{Key: "net.test", Before: "0", After: "1", Status: "changed"}}
	}
	var report sysctlReportView
	before := len(auditActions(t, f))
	if code := viewer.do("GET", "/api/v1/system/sysctl", nil, &report); code != 200 || len(report.Items) != 1 || report.Items[0].Key != "net.test" {
		t.Fatal(code, report)
	}
	if code := viewer.do("POST", "/api/v1/system/sysctl", nil, nil); code != 403 {
		t.Fatal("viewer applied", code)
	}
	if len(applied) != 1 || applied[0] || len(auditActions(t, f)) != before {
		t.Fatal("reading changed or audited something:", applied)
	}
	report = sysctlReportView{}
	if code := owner.do("POST", "/api/v1/system/sysctl", nil, &report); code != 200 || len(report.Items) != 1 || report.Items[0].Status != "changed" {
		t.Fatal(code, report)
	}
	if len(applied) != 2 || !applied[1] {
		t.Fatal("not applied:", applied)
	}
	if rows := auditActions(t, f); len(rows) != before+1 || rows[0] != "system.sysctl" {
		t.Fatal("audit:", rows)
	}
}
