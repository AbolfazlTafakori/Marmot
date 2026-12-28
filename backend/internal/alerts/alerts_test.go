package alerts

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/node"
)

const token = "12345:abcdefghijklmnopqrstuvwxyz"

type fakeSource struct {
	mu sync.Mutex
	c  config.Config
	up bool
}

func (f *fakeSource) Config() *config.Config { f.mu.Lock(); defer f.mu.Unlock(); c := f.c; return &c }
func (f *fakeSource) Snapshot() node.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	state := "down"
	if f.up {
		state = node.PeerUp
	}
	return node.Status{Peers: []node.PeerStatus{{ID: "nl", State: state}}}
}

type call struct {
	path string
	body map[string]any
}

func server(t *testing.T, answer func(path string) (int, string)) (*httptest.Server, func() []call) {
	var mu sync.Mutex
	var calls []call
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		c := call{path: r.URL.Path}
		_ = json.Unmarshal(raw, &c.body)
		mu.Lock()
		calls = append(calls, c)
		mu.Unlock()
		code, text := answer(r.URL.Path)
		w.WriteHeader(code)
		_, _ = io.WriteString(w, text)
	}))
	t.Cleanup(s.Close)
	return s, func() []call { mu.Lock(); defer mu.Unlock(); return append([]call(nil), calls...) }
}

func tokenFile(t *testing.T) string {
	f := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(f, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestOutageIsReportedOnce(t *testing.T) {
	code := http.StatusOK
	s, calls := server(t, func(string) (int, string) { return code, "{}" })
	src := &fakeSource{}
	src.c.Node.ID = "ir"
	src.c.Alerts = config.Alerts{TelegramTokenFile: tokenFile(t), TelegramChatID: 7, TelegramAPI: s.URL, After: config.Duration(30 * time.Second)}
	w := &watcher{src: src, log: slog.New(slog.DiscardHandler), peers: map[string]*peerState{}}
	now := time.Now()
	step := func(up bool, d time.Duration) int {
		src.mu.Lock()
		src.up = up
		src.mu.Unlock()
		now = now.Add(d)
		w.step(t.Context(), now)
		return len(calls())
	}
	if n := step(false, 0) + step(false, time.Hour); n != 0 {
		t.Fatal("a peer that never was up was reported")
	}
	step(true, time.Second)
	if n := step(false, time.Second); n != 0 {
		t.Fatal("reported at once")
	}
	if n := step(true, 10*time.Second); n != 0 {
		t.Fatal("a short outage was reported")
	}
	step(false, time.Second)
	code = http.StatusBadGateway
	if n := step(false, 31*time.Second); n != 1 {
		t.Fatalf("%d calls after the outage", n)
	}
	code = http.StatusOK
	if n := step(false, 31*time.Second); n != 2 {
		t.Fatalf("%d calls: the failed one was not repeated", n)
	}
	step(false, time.Minute)
	if n := step(true, time.Minute); n != 3 {
		t.Fatalf("%d calls after the recovery", n)
	}
	got := calls()
	if got[2].path != "/bot"+token+"/sendMessage" || got[2].body["chat_id"] != 7.0 || !strings.Contains(got[1].body["text"].(string), "is down") || !strings.Contains(got[2].body["text"].(string), "is back") {
		t.Fatalf("%+v", got)
	}
}

func TestErrorsHideTheToken(t *testing.T) {
	a := config.Alerts{TelegramTokenFile: tokenFile(t), TelegramChatID: 7, TelegramAPI: "http://127.0.0.1:1"}
	err := Test(t.Context(), a, "ir")
	if err == nil || strings.Contains(err.Error(), "abcdefghij") {
		t.Fatalf("err = %v", err)
	}
}

func TestCommandsOnlyFromTheChat(t *testing.T) {
	var once sync.Once
	s, calls := server(t, func(path string) (int, string) {
		out := `{"result":[]}`
		if strings.HasSuffix(path, "getUpdates") {
			once.Do(func() {
				at := time.Now().Unix()
				raw, _ := json.Marshal(map[string]any{"result": []any{
					map[string]any{"update_id": 1, "message": map[string]any{"text": "/status", "date": at, "chat": map[string]any{"id": 99}}},
					map[string]any{"update_id": 2, "message": map[string]any{"text": "/status@bot", "date": at, "chat": map[string]any{"id": 7}}},
				}})
				out = string(raw)
			})
			time.Sleep(20 * time.Millisecond)
		}
		return http.StatusOK, out
	})
	src := &fakeSource{up: true}
	src.c.Alerts = config.Alerts{TelegramTokenFile: tokenFile(t), TelegramChatID: 7, TelegramAPI: s.URL, TelegramCommands: true}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); Run(ctx, src, slog.New(slog.DiscardHandler), nil) }()
	time.Sleep(300 * time.Millisecond)
	cancel()
	<-done
	var answers []call
	for _, c := range calls() {
		if strings.HasSuffix(c.path, "sendMessage") {
			answers = append(answers, c)
		}
	}
	if len(answers) != 1 || answers[0].body["chat_id"] != 7.0 || !strings.Contains(answers[0].body["text"].(string), "nl") {
		t.Fatalf("answers = %+v", answers)
	}
}

func TestWebhook(t *testing.T) {
	s, calls := server(t, func(string) (int, string) { return http.StatusNoContent, "" })
	if err := Test(t.Context(), config.Alerts{WebhookURL: s.URL + "/hook"}, "ir"); err != nil {
		t.Fatal(err)
	}
	if c := calls(); len(c) != 1 || c[0].body["kind"] != "test" || c[0].body["node"] != "ir" {
		t.Fatalf("%+v", c)
	}
}
