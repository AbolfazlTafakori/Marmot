package link

import "testing"

func TestPairingOptionsNoPrivateECH(t *testing.T) {
	orig := map[string]any{"ech": "public", "ech_key": "private", "mask": "shared"}
	out := pairingOptions(orig)
	if out["ech_key"] != nil || out["mask"] != "shared" || out["ech"] != "public" || orig["ech_key"] != "private" {
		t.Fatal("private key exported or public data lost")
	}
}
