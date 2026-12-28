package api

import (
	"os"
	"testing"
)

func revisions(t *testing.T, c *client) []configRevisionView {
	t.Helper()
	var rows []configRevisionView
	if code := c.do("GET", "/api/v1/config/history", nil, &rows); code != 200 {
		t.Fatal(code)
	}
	return rows
}

func TestConfigHistoryIsReadWithoutWriting(t *testing.T) {
	f := newFixture(t)
	c := f.login("root", ownerPassword)
	// The configuration the server started with is there from the start.
	rows := revisions(t, c)
	if len(rows) != 1 || !rows[0].Active || rows[0].Version != qaRevision(t, f) {
		t.Fatalf("at start: %+v", rows)
	}
	if err := os.RemoveAll(f.srv.historyDir()); err != nil {
		t.Fatal(err)
	}
	if rows := revisions(t, c); len(rows) != 0 {
		t.Fatalf("reading wrote a revision: %+v", rows)
	}
	// An edit by hand becomes a revision when the node is told to apply it.
	raw, err := os.ReadFile(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.cfgPath, append(raw, "# by hand\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := c.do("POST", "/api/v1/node/reload", nil, nil); code != 204 {
		t.Fatal("reload", code)
	}
	rows = revisions(t, c)
	if len(rows) != 1 || !rows[0].Active || rows[0].Version != qaRevision(t, f) {
		t.Fatalf("after reload: %+v", rows)
	}
}
