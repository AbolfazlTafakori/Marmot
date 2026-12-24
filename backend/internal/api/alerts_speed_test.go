package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"marmot/internal/config"
)

func TestAlertsKeepTheTokenPrivate(t *testing.T) {
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	const token = "12345:abcdefghijklmnopqrstuvwxyz"
	if code := owner.do("POST", "/api/v1/alerts/test", struct{}{}, nil); code != http.StatusConflict {
		t.Fatalf("test without a destination: %d", code)
	}
	if code := owner.do("PUT", "/api/v1/alerts", alertsView{TelegramToken: "nonsense", TelegramChatID: 5}, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("bad token: %d", code)
	}
	var v alertsView
	if code := owner.do("PUT", "/api/v1/alerts", alertsView{TelegramToken: token, TelegramChatID: -100123, AfterSeconds: 60}, &v); code != 200 {
		t.Fatalf("save: %d", code)
	}
	if v.TelegramToken != "" || !v.TelegramTokenSet || v.TelegramChatID != -100123 || v.AfterSeconds != 60 {
		t.Fatalf("%+v", v)
	}
	raw, _ := os.ReadFile(f.cfgPath)
	first := f.node.Config().Alerts.TelegramTokenFile
	saved, err := os.ReadFile(first)
	if err != nil || strings.TrimSpace(string(saved)) != token || strings.Contains(string(raw), token) {
		t.Fatalf("token file %q: %q %v", first, saved, err)
	}
	// A change without the token keeps it, a new one replaces the file.
	if code := owner.do("PUT", "/api/v1/alerts", alertsView{TelegramChatID: 7, AfterSeconds: 60}, &v); code != 200 || !v.TelegramTokenSet || f.node.Config().Alerts.TelegramTokenFile != first {
		t.Fatalf("%d %+v", code, v)
	}
	if code := owner.do("PUT", "/api/v1/alerts", alertsView{WebhookURL: "http://127.0.0.1:1/"}, &v); code != 200 || v.TelegramTokenSet {
		t.Fatalf("%d %+v", code, v)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatal("the unused token file is still there")
	}
}

func TestAlertsTestReachesTheWebhook(t *testing.T) {
	f := newFixture(t)
	got := make(chan string, 1)
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- string(b)
	}))
	defer hook.Close()
	owner := f.login("root", ownerPassword)
	if code := owner.do("PUT", "/api/v1/alerts", alertsView{WebhookURL: hook.URL}, nil); code != 200 {
		t.Fatal(code)
	}
	if code := owner.do("POST", "/api/v1/alerts/test", struct{}{}, nil); code != http.StatusNoContent {
		t.Fatal(code)
	}
	if b := <-got; !strings.Contains(b, `"kind":"test"`) {
		t.Fatal(b)
	}
}

func TestSteeringLimitAndTargets(t *testing.T) {
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	var v steeringView
	if code := owner.do("GET", "/api/v1/steering", nil, &v); code != 200 || v.MaxConnsPerIP == nil || *v.MaxConnsPerIP != 0 {
		t.Fatalf("%d %+v", code, v)
	}
	limit, targets := 200, map[string][]string{"443": {"10.0.0.2:443", "10.0.0.3:443"}}
	v.MaxConnsPerIP, v.Targets = &limit, &targets
	if code := owner.do("PUT", "/api/v1/steering", v, &v); code != 200 || *v.MaxConnsPerIP != 200 || len((*v.Targets)["443"]) != 2 {
		t.Fatalf("%d %+v", code, v)
	}
	v.MaxConnsPerIP, v.Targets = nil, nil // an older panel does not know them
	if code := owner.do("PUT", "/api/v1/steering", v, &v); code != 200 || *v.MaxConnsPerIP != 200 || len(*v.Targets) != 1 {
		t.Fatalf("%d %+v", code, v)
	}
	bad := map[string][]string{"443": {"10.0.0.2:22"}}
	v.Targets = &bad
	if code := owner.do("PUT", "/api/v1/steering", v, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("protected target port: %d", code)
	}
	if _, err := config.LoadFile(f.cfgPath); err != nil {
		t.Fatal(err)
	}
}

func TestSpeedTestRequestIsChecked(t *testing.T) {
	f := newFixture(t)
	f.addAdmin("eye", ownerPassword, "viewer")
	owner, viewer := f.login("root", ownerPassword), f.login("eye", ownerPassword)
	for body, want := range map[speedTestRequest]int{
		{Peer: "a b"}:                 http.StatusBadRequest,
		{Peer: "nl-01", Seconds: 99}:  http.StatusBadRequest,
		{Peer: "nl-01", Streams: 100}: http.StatusBadRequest,
		{Peer: "nl-01"}:               http.StatusBadGateway, // no such peer
	} {
		if code := owner.do("POST", "/api/v1/node/speedtest", body, nil); code != want {
			t.Errorf("%+v: %d, want %d", body, code, want)
		}
	}
	if code := viewer.do("POST", "/api/v1/node/speedtest", speedTestRequest{Peer: "nl-01"}, nil); code != http.StatusForbidden {
		t.Errorf("viewer: %d", code)
	}
}
