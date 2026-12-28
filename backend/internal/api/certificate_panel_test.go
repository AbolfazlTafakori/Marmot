package api

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"marmot/internal/config"
)

const certPath = "/api/v1/node/certificates"

// Every request here ends before the issuer is contacted: DNS validation has
// no token, and HTTP validation finds port 80 reserved.
func TestCertificatePanel(t *testing.T) {
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	b := &f.srv.certificates
	const domain = "panel.example.org"
	zone := strings.Repeat("a", 32)
	req := func(action string) map[string]any {
		return map[string]any{"domain": " Panel.Example.org ", "method": "dns-01", "zone": zone, "action": action, "consent": true}
	}
	post := func(body map[string]any, status int, code string) {
		t.Helper()
		var e errorView
		var out any
		if status != 200 {
			out = &e
		}
		if got := owner.do("POST", certPath, body, out); got != status || e.Code != code {
			t.Errorf("%v: %d %q, want %d %q", body, got, e.Code, status, code)
		}
	}
	plans := func() map[string]certPlan {
		t.Helper()
		var v struct {
			Plans map[string]certPlan `json:"plans"`
		}
		if code := owner.do("GET", certPath, nil, &v); code != 200 || v.Plans == nil {
			t.Fatal(code, v.Plans)
		}
		return v.Plans
	}
	saved := func() certPlan {
		t.Helper()
		var reloaded certificateBook
		reloaded.init(filepath.Dir(b.dir))
		return reloaded.plans[domain]
	}
	audits := func() []string {
		var out []string
		for _, a := range auditActions(t, f) {
			if strings.HasPrefix(a, "certificate.") {
				out = append(out, a)
			}
		}
		return out
	}

	if len(plans()) != 0 {
		t.Fatal("plans on a new node")
	}
	post(map[string]any{"domain": domain, "path": "x"}, 422, "operation")
	noConsent := req("stage")
	noConsent["consent"] = false
	post(noConsent, 422, "consent")
	for field, bad := range map[string]string{"domain": "../etc", "method": "tls-alpn-01", "zone": "short"} {
		body := req("stage")
		body[field] = bad
		post(body, 422, "consent")
	}
	post(req("delete"), 422, "operation")
	post(map[string]any{"domain": domain, "action": "disable"}, 422, "consent") // nothing to disable
	b.work.Lock()
	post(req("stage"), 409, "busy")
	b.work.Unlock()
	post(req("stage"), 422, "token")
	post(req("issue"), 409, "stage_required")
	if len(plans()) != 0 || len(audits()) != 0 {
		t.Fatal("refused requests left a trace:", plans(), audits())
	}

	// HTTP validation is refused while the node itself uses port 80.
	if _, _, err := f.srv.mutateConfig(func(c *config.Config) error {
		c.Steering.ProtectedPorts = append(c.Steering.ProtectedPorts, 80)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	post(map[string]any{"domain": domain, "method": "http-01", "action": "stage", "consent": true}, 422, "port80")

	tag := "dns-01." + zone
	staged := certPlan{Domain: domain, Method: "dns-01", Zone: zone, Staged: tag}
	if !b.save(staged) && (os.MkdirAll(b.dir, 0o700) != nil || !b.save(staged)) {
		t.Fatal("seed")
	}
	post(req("issue"), 422, "token")
	p := saved()
	if p.Error != "token" || p.Attempts != 1 || p.Enabled || p.File != "" || !p.Next.IsZero() {
		t.Fatalf("failed first issue: %+v", p)
	}

	// A failed re-issue keeps the certificate that is in use.
	live := certPlan{Domain: domain, Method: "dns-01", Zone: zone, Staged: tag, Enabled: true, File: "old.pem",
		Expires: time.Now().Add(30 * 24 * time.Hour).UTC().Truncate(time.Second), Attempts: 2}
	if !b.save(live) {
		t.Fatal("seed")
	}
	post(req("issue"), 422, "token")
	p = saved()
	if !p.Enabled || p.File != "old.pem" || !p.Expires.Equal(live.Expires) || p.Error != "token" || p.Attempts != 3 {
		t.Fatalf("lost the working certificate: %+v", p)
	}

	limited := live
	limited.Error, limited.Next = "rate_limited", time.Now().Add(time.Hour)
	if !b.save(limited) {
		t.Fatal("seed")
	}
	post(req("issue"), 429, "rate_limited")

	post(map[string]any{"domain": domain, "action": "disable"}, 200, "")
	p = saved()
	if p.Enabled || !p.Next.IsZero() || p.Staged != "" || p.File != "old.pem" {
		t.Fatalf("disable: %+v", p)
	}
	if got, want := audits(), []string{"certificate.disable", "certificate.issue", "certificate.issue"}; !slices.Equal(got, want) {
		t.Fatal(got)
	}

	// A schedule that cannot be written is reported.
	b.dir = filepath.Join(f.cfgPath, "blocked")
	post(map[string]any{"domain": domain, "action": "disable"}, 500, "storage")
}
