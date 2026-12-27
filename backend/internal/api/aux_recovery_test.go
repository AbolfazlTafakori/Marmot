package api

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"marmot/internal/config"
)

func TestBrokenAuxiliaries(t *testing.T) {
	f := namedFixture(t, "iran-01")
	base := f.cfgPath
	dir := f.node.Config().API.DataDir
	for _, file := range []string{base + ".shared", base + ".access-revert", filepath.Join(dir, "acme", "plans.json"), filepath.Join(dir, "panel-alerts.json"), filepath.Join(dir, "panel-restarts.json"), filepath.Join(dir, "carrier-permissions.json")} {
		t.Run(filepath.Base(file), func(t *testing.T) {
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			before, _, _ := f.srv.readConfigFile()
			if err := os.WriteFile(file, []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := RecoverConfigFile(base); err != nil {
				t.Error(err)
			}
			after, _, _ := f.srv.readConfigFile()
			if !bytes.Equal(before, after) {
				t.Fatal("changed config")
			}
			if _, err := os.Stat(file + ".review"); err != nil {
				t.Error("missing warning")
			}
			if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
				t.Error("corrupt auxiliary still active")
			}
		})
	}
}
func TestSharedRecoveryConflict(t *testing.T) {
	a, _, o, p, _ := sharedFixtures(t)
	r, status := a.srv.sharedRun(t.Context(), o, sharedMsg{Action: "preview", Spec: p}, freePort(t))
	if status != 200 || a.srv.sharedStep(o, sharedMsg{Action: "prepare", Token: r.Token}).Code != "prepared" {
		t.Fatal("prepare")
	}
	_, _, err := a.srv.mutateConfig(func(*config.Config) error { return nil })
	var ae *apiError
	if !errors.As(err, &ae) || ae.status != 409 || ae.code != "shared_pending" {
		t.Error("concurrent write allowed")
	}
	data, _, _ := a.srv.readConfigFile()
	doc, _ := readTree(data)
	doc["tunnels"].([]map[string]any)[0]["name"] = "concurrent"
	changed, _ := encodeTree(doc)
	if err := writeFileAtomic(a.cfgPath, changed); err != nil {
		t.Fatal(err)
	}
	if _, err := RecoverConfigFile(a.cfgPath); err != nil {
		t.Error(err)
	}
	now, _, _ := a.srv.readConfigFile()
	if !bytes.Equal(now, changed) {
		t.Fatal("lost edit")
	}
	client := a.login("root", ownerPassword)
	var warnings []string
	if client.do("GET", "/api/v1/recovery", nil, &warnings) != 200 || len(warnings) != 1 || warnings[0] != "shared" {
		t.Fatal("missing review")
	}
	if client.do("POST", "/api/v1/recovery", map[string]string{"file": "shared"}, &warnings) != 200 || len(warnings) != 0 {
		t.Fatal("owner acknowledgement")
	}
	b, err := sharedLoad(a.cfgPath)
	if err != nil || b.Pending != nil || len(b.Grants) != 0 {
		t.Error("shared state not cleared")
	}
}

func TestAccessRecoveryDenyExternal(t *testing.T) {
	f := namedFixture(t, "iran-01")
	if err := os.WriteFile(f.cfgPath+".access-revert", []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := RecoverConfigFile(f.cfgPath); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	f.srv.handler.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("untrusted address returned %d", rec.Code)
	}
}
