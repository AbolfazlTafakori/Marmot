package tls

import (
	"bytes"

	"os"
	"path/filepath"
	"testing"
	"time"

	"marmot/internal/testcert"
)

func TestLiveCertificate(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "pair.pem")

	b, _ := testcert.Loopback(t)
	initial, err := selfSigned("previous.example")
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := os.ReadFile(b["cert_file"].(string))
	key, _ := os.ReadFile(b["key_file"].(string))
	if err = os.WriteFile(file, append(cert, key...), 0600); err != nil {
		t.Fatal(err)
	}
	get := ReloadPair(file, file, initial)
	rotated, e := get(nil)
	if e != nil || rotated == nil || bytes.Equal(rotated.Certificate[0], initial.Certificate[0]) {
		t.Fatal("rotation failed")
	}
	_ = os.WriteFile(file, []byte("broken"), 0600)
	time.Sleep(1100 * time.Millisecond)
	retry, e := get(nil)
	if e != nil || retry != rotated {
		t.Fatal("lost good pair")
	}
}
