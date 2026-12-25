package native

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

func TestLinkSecret(t *testing.T) {
	t.Chdir(t.TempDir())
	peer, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	own, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := own.SaveIdentity("identity.key"); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join("fleet", "marmot-kernel@link0")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(dir, "peer"), config.FormatPublicKey(peer.PublicKey()))
	if _, err := linkSecret(dir); err == nil {
		t.Fatal("identities used outside a fleet")
	}
	t.Setenv("MARMOT_FLEET_PROFILES", "1")
	got, err := linkSecret(dir)
	want, _ := peer.Shared(own.PublicKey(), "marmot ipsec link")
	if err != nil || !bytes.Equal(got, want) {
		t.Fatal("the far node computes another secret", err)
	}
	chosen := bytes.Repeat([]byte{9}, 32)
	write(filepath.Join(dir, "secret"), base64.StdEncoding.EncodeToString(chosen)+"\n")
	if got, err = linkSecret(dir); err != nil || !bytes.Equal(got, chosen) {
		t.Fatal("the administrator's secret was ignored", err)
	}
	write(filepath.Join(dir, "secret"), "short")
	if _, err = linkSecret(dir); err == nil {
		t.Fatal("a broken secret fell back to another")
	}
}
