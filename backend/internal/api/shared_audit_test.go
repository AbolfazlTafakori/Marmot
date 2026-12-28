package api

import (
	"testing"

	"marmot/internal/config"
)

// Every authenticated peer reaches this handler, with or without a grant.
func TestPeerCannotFloodAudit(t *testing.T) {
	a, b, _, _, _ := sharedFixtures(t)
	key := config.FormatPublicKey(a.node.PublicKey())
	if _, code := b.srv.sharedGrant("iran-01", key, &sharedGrant{}); code != "" {
		t.Fatal(code)
	}
	count := func() int {
		n, cur := 0, int64(0)
		for {
			rows, next, err := b.store.ListAudit(t.Context(), cur, 200)
			if err != nil {
				t.Fatal(err)
			}
			n += len(rows)
			if next == 0 {
				return n
			}
			cur = next
		}
	}
	before := count()
	for range 300 {
		b.srv.sharedIncoming("iran-01", key, []byte("garbage\n"))
		b.srv.sharedIncoming("iran-01", key, []byte(`{"action":"probe"}`))
	}
	if n := count() - before; n == 0 || n > 10 {
		t.Errorf("600 rejected messages wrote %d audit rows, want a few", n)
	}
}

func auditActions(t *testing.T, f *fixture) []string {
	t.Helper()
	rows, _, err := f.store.ListAudit(t.Context(), 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	actions := make([]string, len(rows))
	for i, row := range rows {
		actions[i] = row.Action
	}
	return actions
}

// Opening the shared-tunnel page is a read on both nodes. Rows written for it
// bury the changes an owner looks for.
func TestSharedReadsAreNotAudited(t *testing.T) {
	a, b, o, _, g := sharedFixtures(t)
	ac, bc := a.login("root", ownerPassword), b.login("root", ownerPassword)
	beforeA, beforeB := len(auditActions(t, a)), len(auditActions(t, b))
	var report sharedReport
	for range 3 {
		if code := ac.do("GET", "/api/v1/peers/"+o.Peer+"/shared", nil, &report); code != 200 || report.Remote.Code != "allowed" {
			t.Fatal(code, report.Remote.Code)
		}
		if code := ac.do("HEAD", "/api/v1/peers/"+o.Peer+"/shared", nil, nil); code != 200 {
			t.Fatal("head", code)
		}
	}
	if rows := auditActions(t, a); len(rows) != beforeA {
		t.Error("reading node wrote", rows[:len(rows)-beforeA])
	}
	if rows := auditActions(t, b); len(rows) != beforeB {
		t.Error("probed node wrote", rows[:len(rows)-beforeB])
	}
	// Changes stay audited.
	if code := bc.do("PUT", "/api/v1/peers/iran-01/shared", g, nil); code != 200 {
		t.Fatal("grant", code)
	}
	if rows := auditActions(t, b); len(rows) != beforeB+1 || rows[0] != "shared.PUT" {
		t.Error("grant change not audited:", rows[0])
	}
	if code := ac.do("POST", "/api/v1/peers/"+o.Peer+"/shared", sharedMsg{Action: "bogus"}, nil); code != 422 {
		t.Fatal("post", code)
	}
	if rows := auditActions(t, a); len(rows) != beforeA+1 || rows[0] != "shared.POST" {
		t.Error("refused change not audited:", rows[0])
	}
}
