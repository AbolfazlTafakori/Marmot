package entryfailover

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"marmot/internal/config"
)

func TestLocalTXT(t *testing.T) {
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/zones/zone/dns_records" || r.Method == "DELETE" && r.URL.Path == "/zones/zone/dns_records/sample" {
			calls.Add(1)
		} else {
			t.Error("wrong target")
		}
		fmt.Fprint(w, `{"success":true,"result":{"id":"sample"}}`)
	}))
	defer mock.Close()
	p, err := newProvider(config.EntryFailover{CloudflareZone: "zone", CloudflareAPI: mock.URL})
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := p.presentRecord(context.Background(), "_acme-challenge.demo.example", "challenge", 0)
	if err != nil {
		t.Fatal(err)
	}
	cleanup()
	if calls.Load() != 2 {
		t.Fatal("cleanup missing")
	}
}
