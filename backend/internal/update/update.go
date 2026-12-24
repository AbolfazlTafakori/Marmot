// Package update replaces the marmot binary with a signed release.
//
// A release directory holds the archives, release.json (version and SHA-256
// of every file) and release.json.sig, an Ed25519 signature of it. The
// signature is checked against a key built into the running binary or given
// by the operator, never one that came with the download.
package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	// Manifest names the signed file of a release.
	Manifest = "release.json"
	// Signature names the file that signs Manifest.
	Signature = Manifest + ".sig"

	signContext = "marmot release v1\n" // keeps the key's signatures apart from others
	maxManifest = 64 << 10
	maxArchive  = 256 << 20
	maxBinary   = 512 << 20
)

// Release is the signed manifest.
type Release struct {
	Version string            `json:"version"`
	Files   map[string]string `json:"files"` // name to SHA-256
}

// Sign writes release.json and its signature for the files of dir.
func Sign(dir, version string, key ed25519.PrivateKey) error {
	if _, ok := parseVersion(version); !ok {
		return fmt.Errorf("update: %q is not a version like v1.2.3", version)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	r := Release{Version: version, Files: map[string]string{}}
	for _, e := range entries {
		if e.Name() == Manifest || e.Name() == Signature || !e.Type().IsRegular() {
			continue
		}
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		_ = f.Close()
		if err != nil {
			return err
		}
		r.Files[e.Name()] = hex.EncodeToString(h.Sum(nil))
	}
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	sig := ed25519.Sign(key, append([]byte(signContext), raw...))
	if err := os.WriteFile(filepath.Join(dir, Manifest), raw, 0o644); err != nil { //nolint:gosec // published
		return err
	}
	return os.WriteFile(filepath.Join(dir, Signature), []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o644) //nolint:gosec // published
}

// Open verifies a manifest.
func Open(raw, sig []byte, key ed25519.PublicKey) (*Release, error) {
	s, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, append([]byte(signContext), raw...), s) {
		return nil, errors.New("update: the release is not signed by the trusted key")
	}
	var r Release
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("update: %w", err)
	}
	if _, ok := parseVersion(r.Version); !ok {
		return nil, errors.New("update: the release has no valid version")
	}
	return &r, nil
}

// Source reads files of a release from an https URL or a local directory.
type Source struct {
	Base   string
	Client *http.Client
}

func (s Source) read(ctx context.Context, name string, limit int64) ([]byte, error) {
	var r io.ReadCloser
	if !strings.Contains(s.Base, "://") {
		f, err := os.Open(filepath.Join(s.Base, name))
		if err != nil {
			return nil, err
		}
		r = f
	} else {
		u, err := url.Parse(s.Base)
		if err != nil || u.Scheme != "https" && !loopback(u.Hostname()) {
			return nil, errors.New("update: the source must be https:// or a directory")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(s.Base, "/")+"/"+name, nil)
		if err != nil {
			return nil, err
		}
		c := s.Client
		if c == nil {
			c = http.DefaultClient
		}
		resp, err := c.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			return nil, fmt.Errorf("update: %s: %s", name, resp.Status)
		}
		r = resp.Body
	}
	defer func() { _ = r.Close() }()
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = fmt.Errorf("update: %s is too large", name)
	}
	return data, err
}

func loopback(host string) bool { return host == "127.0.0.1" || host == "::1" }

// Latest returns the verified manifest of the source.
func (s Source) Latest(ctx context.Context, key ed25519.PublicKey) (*Release, error) {
	raw, err := s.read(ctx, Manifest, maxManifest)
	if err != nil {
		return nil, err
	}
	sig, err := s.read(ctx, Signature, maxManifest)
	if err != nil {
		return nil, err
	}
	return Open(raw, sig, key)
}

// Binary returns the marmot binary of r for this machine.
func (s Source) Binary(ctx context.Context, r *Release) ([]byte, error) {
	name := "marmot-" + runtime.GOOS + "-" + runtime.GOARCH + ".tar.gz"
	want, ok := r.Files[name]
	if !ok {
		return nil, fmt.Errorf("update: release %s has no %s", r.Version, name)
	}
	data, err := s.read(ctx, name, maxArchive)
	if err != nil {
		return nil, err
	}
	if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != want {
		return nil, fmt.Errorf("update: %s does not match the signed checksum", name)
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err != nil {
			return nil, fmt.Errorf("update: no marmot binary in %s: %w", name, err)
		}
		if h.Typeflag == tar.TypeReg && filepath.Base(h.Name) == "marmot" {
			bin, err := io.ReadAll(io.LimitReader(tr, maxBinary+1))
			if err == nil && len(bin) > maxBinary {
				err = errors.New("update: the binary is too large")
			}
			return bin, err
		}
	}
}

// Previous is where Install keeps the replaced binary.
func Previous(exe string) string { return exe + ".previous" }

// Install puts bin in place of exe in one step and keeps the old file. The
// new binary must run and report version first.
func Install(ctx context.Context, exe string, bin []byte, version string) error {
	info, err := os.Stat(exe)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(exe), ".marmot-update-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }() // gone after the rename
	_, err = f.Write(bin)
	err = errors.Join(err, f.Sync(), f.Close(), os.Chmod(tmp, info.Mode().Perm()))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, tmp, "version").Output() //nolint:gosec // verified above
	if err != nil {
		return fmt.Errorf("update: the new binary does not run here: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != version {
		return fmt.Errorf("update: the new binary says it is %q, not %q", got, version)
	}
	if err := copyAttributes(exe, tmp); err != nil {
		return err
	}
	return swap(exe, tmp)
}

// swap makes next the binary and the old one Previous. exe exists throughout.
func swap(exe, next string) error {
	prev := Previous(exe)
	if err := os.Remove(prev); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Link(exe, prev); err != nil {
		return fmt.Errorf("update: keep the old binary: %w", err)
	}
	return os.Rename(next, exe)
}

// Rollback puts the previous binary back; the replaced one becomes Previous,
// so that a second rollback undoes the first.
func Rollback(exe string) error {
	tmp := exe + ".rollback"
	if err := os.Rename(Previous(exe), tmp); err != nil {
		return fmt.Errorf("update: no previous binary to return to: %w", err)
	}
	if err := swap(exe, tmp); err != nil {
		return errors.Join(err, os.Rename(tmp, Previous(exe)))
	}
	return nil
}

// Newer reports whether version a is later than b. A development build is
// older than any release.
func Newer(a, b string) bool {
	x, ok := parseVersion(a)
	if !ok {
		return false
	}
	y, ok := parseVersion(b)
	if !ok {
		return true
	}
	for i := range x.n {
		if x.n[i] != y.n[i] {
			return x.n[i] > y.n[i]
		}
	}
	switch {
	case x.pre == y.pre:
		return false
	case x.pre == "":
		return true
	case y.pre == "":
		return false
	}
	p, q := strings.Split(x.pre, "."), strings.Split(y.pre, ".")
	for i := 0; i < len(p) && i < len(q); i++ {
		if p[i] == q[i] {
			continue
		}
		m, err1 := strconv.Atoi(p[i])
		n, err2 := strconv.Atoi(q[i])
		switch {
		case err1 == nil && err2 == nil:
			return m > n
		case err1 != nil && err2 != nil:
			return p[i] > q[i]
		}
		return err1 != nil // numbers come before words
	}
	return len(p) > len(q)
}

type semver struct {
	n   [3]int
	pre string
}

func parseVersion(s string) (semver, bool) {
	var v semver
	s, ok := strings.CutPrefix(s, "v")
	if !ok {
		return v, false
	}
	s, _, _ = strings.Cut(s, "+")
	s, v.pre, _ = strings.Cut(s, "-")
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v.n[i] = n
	}
	return v, true
}
