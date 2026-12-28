package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marmot/internal/alerts"
	"marmot/internal/api"
	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/node"
	"marmot/internal/store"
	"marmot/internal/testports"
)

// The rules of the panel's alert page are only of use if the running panel
// delivers what they raise.
func TestPanelServiceDeliversLocalAlertRules(t *testing.T) {
	incoming := make(chan string, 8)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var n alerts.Notice
		_ = json.NewDecoder(r.Body).Decode(&n)
		incoming <- n.Kind
		w.WriteHeader(http.StatusNoContent)
	}))
	defer hook.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "marmot.toml")
	body := fmt.Sprintf("[node]\nid = \"n1\"\nidentity_key_file = \"k\"\n[api]\nlisten = \"127.0.0.1:%d\"\ndata_dir = %q\n[alerts]\nwebhook_url = %q\n",
		testports.Available(t), filepath.ToSlash(dir), hook.URL)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	id, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	n, err := node.New(loaded.Config, id, node.Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = n.Stop() }()
	st, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	srv, err := api.New(api.Config{Node: n, Store: st, ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.AlertMonitor.Set(alerts.Rules{Restart: true}); err != nil {
		t.Fatal(err)
	}
	srv.AlertMonitor.Restart("web", true, time.Now())

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- panelService(srv, n, slog.New(slog.DiscardHandler))(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	select {
	case kind := <-incoming:
		if kind != "restart.failed" {
			t.Fatal("kind", kind)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("the raised rule was never delivered")
	}
}
