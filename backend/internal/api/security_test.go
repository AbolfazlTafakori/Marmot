package api

import (
	"context"
	"encoding/base32"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/node"
	"marmot/internal/store"
)

func TestSecretBasePathForcedPasswordChangeTOTPPolicyAndEmbeddedWebFS(t *testing.T) {
	dir := t.TempDir()
	id, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(dir, "identity.key")
	if err := id.SaveIdentity(keyFile); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "marmot.toml")
	toml := fmt.Sprintf(`[node]
id = "sec-node"
identity_key_file = %q
[api]
listen = "127.0.0.1:%d"
base_path = "/p-9f4c2a"
require_totp = true
data_dir = %q
`, filepath.ToSlash(keyFile), freePort(t), filepath.ToSlash(filepath.Join(dir, "data")))
	if err := os.WriteFile(cfgPath, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.LoadFile(cfgPath)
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
	st, err := store.Open(context.Background(), loaded.Config.API.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := HashPassword(ownerPassword)
	if err != nil {
		t.Fatal(err)
	}
	adm := &store.Admin{
		Username:           "firstadmin",
		PasswordHash:       hash,
		Role:               store.RoleOwner,
		MustChangePassword: true,
	}
	if err := st.CreateAdmin(context.Background(), adm); err != nil {
		t.Fatal(err)
	}

	embedded := fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><script src="/boot.js"></script><script src="/assets/app.js"></script>`)},
		"boot.js":    {Data: []byte(`console.log("boot");`)},
		"assets/app.js": {
			Data:    []byte(`console.log("embedded-panel");`),
			ModTime: time.Unix(1_700_000_000, 0),
		},
	}
	srv, err := New(Config{
		Node:       n,
		Store:      st,
		ConfigPath: cfgPath,
		WebFS:      embedded,
		Version:    "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		_ = n.Stop()
		_ = st.Close()
	})

	// 1. Probing root "/" or "/api/v1/auth/me" outside secret base_path must
	// return an nginx 404 decoy without exposing the panel.
	for _, probePath := range []string{"/", "/api/v1/auth/me"} {
		resp, err := http.Get(ts.URL + probePath)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 404 || !strings.Contains(strings.ToLower(resp.Header.Get("Server")), "nginx") {
			t.Fatalf("probe %s returned status=%d server=%q body=%s", probePath, resp.StatusCode, resp.Header.Get("Server"), string(body))
		}
	}

	// 2. Embedded SPA served under /p-9f4c2a/ rewrites asset paths and injects __MARMOT_BASE__.
	resp, err := http.Get(ts.URL + "/p-9f4c2a/")
	if err != nil {
		t.Fatal(err)
	}
	indexHTML, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(indexHTML), `src="/p-9f4c2a/assets/app.js"`) {
		t.Fatalf("unexpected rewritten index.html: %d %s", resp.StatusCode, string(indexHTML))
	}

	bootResp, err := http.Get(ts.URL + "/p-9f4c2a/boot.js")
	if err != nil {
		t.Fatal(err)
	}
	bootJS, _ := io.ReadAll(bootResp.Body)
	_ = bootResp.Body.Close()
	if !strings.Contains(string(bootJS), `window.__MARMOT_BASE__="/p-9f4c2a"`) {
		t.Fatalf("boot.js missing __MARMOT_BASE__: %s", string(bootJS))
	}

	// 3. Log in under /p-9f4c2a/api/v1/auth/login -> MustChangePassword & TOTPSetupRequired are both true!
	f := &fixture{t: t, ts: ts, srv: srv, node: n, store: st, cfgPath: cfgPath}
	c := f.anon()
	var me meView
	if code := c.do("POST", "/p-9f4c2a/api/v1/auth/login", loginRequest{Username: "firstadmin", Password: ownerPassword}, &me); code != 200 {
		t.Fatalf("login under base_path failed: %d", code)
	}
	c.csrf = me.CSRFToken
	if !me.MustChangePassword || !me.TOTPSetupRequired {
		t.Fatalf("expected MustChangePassword && TOTPSetupRequired, got %+v", me)
	}

	// 4. Protected API is blocked with 403 password_change_required before changing password.
	var errOut errorView
	if code := c.do("GET", "/p-9f4c2a/api/v1/node/status", nil, &errOut); code != 403 || errOut.Code != "password_change_required" {
		t.Fatalf("expected 403 password_change_required, got %d %+v", code, errOut)
	}

	// 5. Change password via PUT /auth/password -> clears MustChangePassword while keeping session active.
	newPass := "brand-new-strong-pass-456"
	var meAfterPass meView
	if code := c.do("PUT", "/p-9f4c2a/api/v1/auth/password", passwordChangeRequest{
		CurrentPassword: ownerPassword,
		NewPassword:     newPass,
	}, &meAfterPass); code != 200 || meAfterPass.MustChangePassword {
		t.Fatalf("password change failed: %d %+v", code, meAfterPass)
	}

	// 6. Now protected API is blocked with 403 totp_setup_required until 2FA is enrolled!
	if code := c.do("GET", "/p-9f4c2a/api/v1/node/status", nil, &errOut); code != 403 || errOut.Code != "totp_setup_required" {
		t.Fatalf("expected 403 totp_setup_required, got %d %+v", code, errOut)
	}

	// 7. Enroll TOTP via POST /auth/totp + PUT /auth/totp -> protected API unlocks!
	var totpStart map[string]string
	if code := c.do("POST", "/p-9f4c2a/api/v1/auth/totp", nil, &totpStart); code != 200 {
		t.Fatalf("totp start failed: %d", code)
	}
	secret := extractTOTPSecretFromURI(t, totpStart["uri"])
	key, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	otp := totpCode(key, uint64(srv.now().Unix()/30))
	if code := c.do("PUT", "/p-9f4c2a/api/v1/auth/totp", map[string]string{"code": otp}, nil); code != 204 {
		t.Fatalf("totp confirm failed: %d", code)
	}

	var status nodeStatusView
	if code := c.do("GET", "/p-9f4c2a/api/v1/node/status", nil, &status); code != 200 || status.NodeID != "sec-node" {
		t.Fatalf("status after completing security onboarding: %d %+v", code, status)
	}
}

func extractTOTPSecretFromURI(t *testing.T, uri string) string {
	t.Helper()
	_, query, ok := strings.Cut(uri, "?")
	if !ok {
		t.Fatalf("bad totp uri %q", uri)
	}
	for _, kv := range strings.Split(query, "&") {
		if v, ok := strings.CutPrefix(kv, "secret="); ok {
			return v
		}
	}
	t.Fatalf("no secret in %q", uri)
	return ""
}
