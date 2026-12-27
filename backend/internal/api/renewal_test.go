package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRenewalBeyondFive(t *testing.T) {
	f := newFixture(t)
	s := f.srv
	plan := certPlan{Domain: "panel.example.org", Method: "dns-01", Zone: strings.Repeat("a", 32), Attempts: 5, Enabled: true, Expires: time.Now().Add(20 * 24 * time.Hour)}
	original := s.certificates.dir
	s.certificates.dir = filepath.Join(f.cfgPath, "blocked")
	for i := 0; i < 8; i++ {
		before := time.Now()
		plan = s.renew(t.Context(), plan)
		if plan.Error != "storage" || plan.Next.Before(before.Add(time.Hour)) || plan.Next.After(time.Now().Add(24*time.Hour)) {
			t.Fatalf("lost retry on failure %d", plan.Attempts)
		}
	}
	s.certificates.dir = original
	plan = s.renew(t.Context(), plan)
	if plan.Error != "token" || !plan.Next.IsZero() {
		t.Fatal("missing token needs owner review")
	}
	plan.Error = "order"
	plan.Next = time.Time{}
	if err := os.MkdirAll(original, 0700); err != nil || !s.certificates.save(plan) {
		t.Fatal("save")
	}
	var loaded certificateBook
	loaded.init(filepath.Dir(original))
	if loaded.plans[plan.Domain].Next.IsZero() {
		t.Fatal("legacy stalled plan")
	}
}

func TestIssuerBackoffFloor(t *testing.T) {
	now := time.Now()
	p := certPlan{Enabled: true, Expires: now.Add(7 * 24 * time.Hour), Error: "rate_limited", Attempts: 9}
	p.retry(now, now.Add(36*time.Hour))
	if !p.Next.Equal(now.Add(36 * time.Hour)) {
		t.Fatal("issuer delay ignored")
	}
	p.retry(p.Expires, time.Time{})
	if !p.Next.IsZero() {
		t.Fatal("retry after expiry")
	}
}
