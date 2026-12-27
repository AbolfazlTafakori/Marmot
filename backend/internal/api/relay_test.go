package api

import (
	"encoding/json"
	"testing"

	"marmot/internal/config"
)

func TestSharedHTTPS(t *testing.T) {
	a, b, o, p, g := sharedFixtures(t)
	p.Port = 443
	p.Target = 443
	p.Protocol = "tcp+udp"
	if !p.valid() {
		t.Error("443 to 443 rejected")
	}
	g.Low = 443
	g.High = 443
	g.Target = 443
	if _, code := b.srv.sharedGrant("iran-01", sharedPeer(b.node.Config(), "iran-01"), &g); code != "" {
		t.Error("grant", code)
	}
	if err := json.Unmarshal([]byte(`{"role":"entry","bind":"0.0.0.0"}`), &p); err != nil {
		t.Fatal(err)
	}
	report, code := a.srv.sharedRun(t.Context(), o, sharedMsg{Action: "preview", Spec: p})
	if code != 200 {
		t.Fatalf("public preview %d local=%s remote=%s", code, report.Local.Code, report.Remote.Code)
	}
}

func TestRemoteEntryConsent(t *testing.T) {
	a, b, o, p, g := sharedFixtures(t)
	p.Role = "exit"
	p.Bind = "0.0.0.0"
	p.Port = 443
	p.Target = 443
	g.Low = 443
	g.High = 443
	g.Target = 443
	key := config.FormatPublicKey(a.node.PublicKey())
	preview := func(want string) {
		t.Helper()
		report, _ := a.srv.sharedRun(t.Context(), o, sharedMsg{Action: "preview", Spec: p})
		if report.Remote.Code != want {
			t.Fatal(report.Local.Code, report.Remote.Code, want)
		}
	}
	if _, code := b.srv.sharedGrant("iran-01", key, &g); code != "" {
		t.Fatal(code)
	}
	preview("denied")
	g.Role = "entry"
	if _, code := b.srv.sharedGrant("iran-01", key, &g); code != "invalid" {
		t.Fatal("low ports require opt-in")
	}
	g.Privileged = true
	if _, code := b.srv.sharedGrant("iran-01", key, &g); code != "" {
		t.Fatal(code)
	}
	preview("denied")
	g.Public = true
	if _, code := b.srv.sharedGrant("iran-01", key, &g); code != "" {
		t.Fatal(code)
	}
	preview("preview")
	p.Target = 444
	preview("denied")
	p.Target = 443
	p.Port = 22
	p.Role = "entry"
	r, _ := a.srv.sharedRun(t.Context(), o, sharedMsg{Action: "preview", Spec: p})
	if r.Local.Code != "conflict" {
		t.Fatal("SSH collision")
	}
}

func TestSharedFinishUnderLoad(t *testing.T) {
	a, b, o, p, _ := sharedFixtures(t)
	report, code := a.srv.sharedRun(t.Context(), o, sharedMsg{Action: "preview", Spec: p})
	if code != 200 {
		t.Fatal(code)
	}
	remote := sharedOwner{Peer: "iran-01", Key: config.FormatPublicKey(a.node.PublicKey()), Remote: true}
	finish := func(action, token string) string {
		return b.srv.sharedStep(remote, sharedMsg{Action: action, Token: token}).Code
	}
	if finish("prepare", report.Token) != "prepared" {
		t.Fatal("prepare")
	}
	for i := 0; i < 60; i++ {
		finish("probe", "")
	}
	if finish("abort", randomToken(24)) != "limited" {
		t.Error("wrong token bypass")
	}
	if finish("commit", report.Token) == "limited" {
		t.Error("commit limited")
	}
	if finish("abort", report.Token) == "limited" {
		t.Error("abort limited")
	}
}
