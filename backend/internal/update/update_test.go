package update

import (
	"archive/tar"
	"compress/gzip"
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func release(t *testing.T, version, script string, key ed25519.PrivateKey) string {
	t.Helper()
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "marmot-"+runtime.GOOS+"-"+runtime.GOARCH+".tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "marmot", Mode: 0o755, Size: int64(len(script)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write([]byte(script))
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()
	if err := Sign(dir, version, key); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestSignedRelease(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	other, _, _ := ed25519.GenerateKey(nil)
	dir := release(t, "v1.2.0", "binary", key)
	web := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer web.Close()
	for _, base := range []string{dir, web.URL} {
		src := Source{Base: base}
		r, err := src.Latest(t.Context(), pub)
		if err != nil {
			t.Fatal(err)
		}
		if bin, err := src.Binary(t.Context(), r); err != nil || string(bin) != "binary" || r.Version != "v1.2.0" {
			t.Fatalf("%q %v", bin, err)
		}
		if _, err := src.Latest(t.Context(), other); err == nil {
			t.Fatal("accepted another key")
		}
	}
	if _, err := (Source{Base: "http://example.com"}).Latest(t.Context(), pub); err == nil {
		t.Fatal("plain http accepted")
	}
	src := Source{Base: dir}
	r, _ := src.Latest(t.Context(), pub)
	for name := range r.Files {
		raw, _ := os.ReadFile(filepath.Join(dir, name))
		raw[len(raw)/2] ^= 1
		_ = os.WriteFile(filepath.Join(dir, name), raw, 0o600)
	}
	if _, err := src.Binary(t.Context(), r); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("changed archive: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, Manifest))
	_ = os.WriteFile(filepath.Join(dir, Manifest), []byte(strings.Replace(string(raw), "v1.2.0", "v9.2.0", 1)), 0o600)
	if _, err := src.Latest(t.Context(), pub); err == nil {
		t.Fatal("changed manifest accepted")
	}
}

func TestInstallAndRollback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs a shell script")
	}
	exe := filepath.Join(t.TempDir(), "marmot")
	old, next := "#!/bin/sh\necho v1.0.0\n", "#!/bin/sh\necho v1.1.0\n"
	if err := os.WriteFile(exe, []byte(old), 0o755); err != nil {
		t.Fatal(err)
	}
	is := func(want string) {
		t.Helper()
		if got, _ := os.ReadFile(exe); string(got) != want {
			t.Fatalf("binary is %q", got)
		}
	}
	if err := Install(t.Context(), exe, []byte("#!/bin/sh\nexit 1\n"), "v1.1.0"); err == nil {
		t.Fatal("installed a broken binary")
	}
	if err := Install(t.Context(), exe, []byte(next), "v1.2.0"); err == nil {
		t.Fatal("installed the wrong version")
	}
	is(old)
	if err := Install(t.Context(), exe, []byte(next), "v1.1.0"); err != nil {
		t.Fatal(err)
	}
	is(next)
	if err := Rollback(exe); err != nil {
		t.Fatal(err)
	}
	is(old)
	if err := Rollback(exe); err != nil {
		t.Fatal(err)
	}
	is(next)
	if list, _ := os.ReadDir(filepath.Dir(exe)); len(list) != 2 {
		t.Fatalf("left behind: %v", list)
	}
}

func TestNewer(t *testing.T) {
	order := []string{"dev", "v0.9.9", "v1.0.0-alpha.2", "v1.0.0-alpha.10", "v1.0.0-beta", "v1.0.0", "v1.0.1", "v1.10.0", "v2.0.0"}
	for i := range order {
		for j := range order {
			if got := Newer(order[i], order[j]); got != (i > j) {
				t.Errorf("Newer(%s, %s) = %v", order[i], order[j], got)
			}
		}
	}
}
