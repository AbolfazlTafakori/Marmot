package api

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

func TestEntryFailoverKeepsTheTokenPrivate(t *testing.T) {
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	id, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	const peer = "ir-main"
	if code := owner.do("POST", "/api/v1/peers", map[string]any{
		"id": peer, "publicKey": config.FormatPublicKey(id.PublicKey()), "weight": 1, "ipv4Pool": []string{"198.51.100.20"},
		"endpoints": []map[string]any{{"transport": "tls", "direction": "outbound", "ports": []uint16{9443}}},
	}, nil); code != http.StatusCreated {
		t.Fatalf("add peer: %d", code)
	}
	rec := entryFailoverRecord{Name: "in.example.com", CloudflareZone: "z1", CloudflareToken: "secret-token", CloudflareAPI: "http://127.0.0.1:1", AfterSeconds: 15, BackSeconds: 60,
		Entries: []failoverEntryView{{PeerID: peer, Address: "192.0.2.1", CheckPort: 443}, {PeerID: peer, Address: "192.0.2.2"}}}
	put := func(r entryFailoverRecord, v any) int {
		return owner.do("PUT", "/api/v1/entry-failover", entryFailoverView{Records: []entryFailoverRecord{r}}, v)
	}
	var v entryFailoverView
	if code := put(rec, &v); code != 200 || len(v.Records) != 1 || v.Records[0].CloudflareToken != "" || !v.Records[0].CloudflareTokenSet {
		t.Fatalf("%d %+v", code, v)
	}
	file := f.node.Config().EntryFailover[0].CloudflareTokenFile
	raw, _ := os.ReadFile(f.cfgPath)
	if b, err := os.ReadFile(file); err != nil || strings.TrimSpace(string(b)) != "secret-token" || strings.Contains(string(raw), "secret-token") {
		t.Fatalf("token file: %q %v", b, err)
	}
	rec.CloudflareToken = ""
	if code := put(rec, &v); code != 200 || f.node.Config().EntryFailover[0].CloudflareTokenFile != file {
		t.Fatalf("the saved token was lost: %d", code)
	}
	moved := rec
	moved.CloudflareAPI = "http://127.0.0.1:2"
	if code := put(moved, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("a saved token went to another address: %d", code)
	}
	bad := rec
	bad.Entries = bad.Entries[:1]
	if code := put(bad, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("one entry: %d", code)
	}
	if code := owner.do("PUT", "/api/v1/entry-failover", entryFailoverView{}, &v); code != 200 || len(v.Records) != 0 {
		t.Fatalf("clear: %d %+v", code, v)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("the unused token file is still there")
	}
}
