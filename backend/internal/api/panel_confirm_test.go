package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"marmot/internal/config"
)

func TestPanelConfirmAccessScope(t *testing.T) {
	f := newFixture(t)
	s := f.srv
	_, v, err := s.readConfigFile()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(accessBackup{Base: "/old/"})
	if err != nil {
		t.Fatal(err)
	}
	path := f.cfgPath + ".access-revert"
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	s.accessRevision = v
	s.accessDeadline = time.Now().Add(time.Minute)
	r := httptest.NewRequest("POST", "https://localhost/", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "example"})
	w := httptest.NewRecorder()
	s.confirmAccess(w, r, nil, "stale")
	if w.Code != 409 {
		t.Fatal("stale confirmation", w.Code)
	}
	w = httptest.NewRecorder()
	s.confirmAccess(w, r, nil, v)
	resp := w.Result()
	defer func() { _ = resp.Body.Close() }()
	cookies := resp.Cookies()
	if w.Code != 200 || len(cookies) != 2 || cookies[0].Path != "/old" || cookies[0].MaxAge != -1 || cookies[1].Path != "/" || !cookies[1].Secure || !cookies[1].HttpOnly || cookies[1].Value != "example" {
		t.Fatal("incorrect scope")
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) || !s.accessDeadline.IsZero() {
		t.Fatal("journal not removed")
	}
}

func TestPanelRehydrateMatchingListener(t *testing.T) {
	c := &config.Config{TransportListen: []config.TransportListen{{Options: map[string]any{"ech": "match", "ech_key": "fixture"}}}}
	raw := []byte("[[transport_listen]]\ntransport='tls'\n[transport_listen.options]\nech='match'\n")
	if !bytes.Contains(hydrateECH(raw, c), []byte("fixture")) {
		t.Fatal("key not restored")
	}
	for _, other := range [][]byte{[]byte("["), bytes.ReplaceAll(raw, []byte("match"), []byte("unknown")), []byte("[[transport_listen]]\ntransport='tls'\n")} {
		if !bytes.Equal(hydrateECH(other, c), other) {
			t.Fatal("modified unrelated listener")
		}
	}
}
