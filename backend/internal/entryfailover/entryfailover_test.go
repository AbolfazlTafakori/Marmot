package entryfailover

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/node"
)

type fakeSource struct {
	conf config.Config
	up   map[string]bool
}

func (f *fakeSource) Config() *config.Config { return &f.conf }
func (f *fakeSource) Snapshot() node.Status {
	var st node.Status
	for id, up := range f.up {
		p := node.PeerStatus{ID: core.NodeID(id), State: "down"}
		if up {
			p.State = node.PeerUp
		}
		st.Peers = append(st.Peers, p)
	}
	return st
}

// lab is a watcher against a fake Cloudflare with one record.
type lab struct {
	*watcher
	src    *fakeSource
	addr   string
	fail   bool
	writes int
	now    time.Time
	closed map[string]bool // public ports that do not answer
}

func newLab(t *testing.T) *lab {
	l := &lab{addr: "192.0.2.1", now: time.Now(), closed: map[string]bool{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" || l.fail {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"message":"no"}]}`))
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zones/z1/dns_records" && r.URL.Query().Get("name") == "in.example.com" && r.URL.Query().Get("type") == "A":
		case r.Method == http.MethodPatch && r.URL.Path == "/zones/z1/dns_records/r1":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			if _, ok := b["proxied"]; ok {
				t.Error("the proxied flag was touched")
			}
			l.addr = b["content"].(string)
			l.writes++
			_, _ = w.Write([]byte(`{"success":true,"result":{}}`))
			return
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []any{map[string]string{"id": "r1", "content": l.addr}}})
	}))
	t.Cleanup(srv.Close)
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l.src = &fakeSource{up: map[string]bool{"ir1": true, "ir2": true}}
	l.src.conf.EntryFailover = []config.EntryFailover{{
		Name: "in.example.com", CloudflareZone: "z1", CloudflareTokenFile: token, CloudflareAPI: srv.URL,
		After: config.Duration(10 * time.Second), Back: config.Duration(time.Minute),
		Entries: []config.FailoverEntry{{PeerID: "ir1", Address: "192.0.2.1", CheckPort: 443}, {PeerID: "ir2", Address: "192.0.2.2"}},
	}}
	l.watcher = &watcher{src: l.src, log: slog.New(slog.DiscardHandler), dial: func(_ context.Context, a string) error {
		if l.closed[a] {
			return errors.New("closed")
		}
		return nil
	}}
	return l
}

// run steps through d and returns when the record first changed.
func (l *lab) run(d time.Duration) time.Duration {
	start, was := l.now, l.addr
	changed := time.Duration(-1)
	for l.now.Sub(start) < d {
		l.step(context.Background(), l.now)
		if changed < 0 && l.addr != was {
			changed = l.now.Sub(start)
		}
		l.now = l.now.Add(checkEvery)
	}
	return changed
}

func TestMovesAndReturnsWithDamping(t *testing.T) {
	l := newLab(t)
	if l.run(time.Minute) >= 0 {
		t.Fatal("moved without a reason")
	}
	l.src.up["ir1"] = false
	if d := l.run(6 * time.Second); d >= 0 {
		t.Fatal("moved on a blip")
	}
	if l.run(20*time.Second) < 0 || l.addr != "192.0.2.2" {
		t.Fatalf("did not move: %s", l.addr)
	}
	l.src.up["ir1"] = true
	if d := l.run(2 * time.Minute); d < 60*time.Second || l.addr != "192.0.2.1" {
		t.Fatalf("returned after %v to %s", d, l.addr)
	}
	// A second failure soon after doubles the proof.
	l.src.up["ir1"] = false
	l.run(20 * time.Second)
	l.src.up["ir1"] = true
	if d := l.run(4 * time.Minute); d < 2*time.Minute {
		t.Fatalf("returned after %v although it flaps", d)
	}
}

func TestClosedPublicPortMoves(t *testing.T) {
	l := newLab(t)
	l.run(10 * time.Second)
	l.closed["192.0.2.1:443"] = true // the tunnel is still up
	if l.run(30*time.Second) < 0 || l.addr != "192.0.2.2" {
		t.Fatalf("stayed on %s", l.addr)
	}
}

func TestStaysWhenNothingWorks(t *testing.T) {
	l := newLab(t)
	l.run(10 * time.Second)
	l.src.up["ir1"], l.src.up["ir2"] = false, false
	if l.run(5*time.Minute) >= 0 || l.writes != 0 {
		t.Fatal("changed the record with no working entry")
	}
}

func TestRetriesAfterProviderError(t *testing.T) {
	l := newLab(t)
	l.run(10 * time.Second)
	l.fail = true
	l.src.up["ir1"] = false
	l.run(time.Minute)
	if l.writes != 0 {
		t.Fatal("wrote through a failing provider")
	}
	l.fail = false
	if l.run(20*time.Second) < 0 {
		t.Fatal("did not retry")
	}
}

func TestWebhookOnly(t *testing.T) {
	var got []Move
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var m Move
		_ = json.NewDecoder(r.Body).Decode(&m)
		got = append(got, m)
	}))
	defer srv.Close()
	l := newLab(t)
	c := &l.src.conf.EntryFailover[0]
	c.CloudflareTokenFile, c.CloudflareZone, c.WebhookURL = "", "", srv.URL
	l.run(10 * time.Second)
	l.src.up["ir1"] = false
	l.run(time.Minute)
	if len(got) != 1 || got[0].To != "192.0.2.2" || got[0].From != "192.0.2.1" || got[0].Peer != "ir2" {
		t.Fatalf("webhook got %+v", got)
	}
}
