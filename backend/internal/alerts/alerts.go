// Package alerts tells the operator about links that go down and come back,
// through a Telegram bot, a webhook, or both.
package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"marmot/internal/config"
	"marmot/internal/node"
)

const (
	defaultAPI     = "https://api.telegram.org"
	checkEvery     = 5 * time.Second
	requestTimeout = 15 * time.Second
	pollTimeout    = 50 * time.Second
	maxAnswer      = 1 << 20
	maxQueued      = 100
	retryAfter     = 30 * time.Second
)

// Source is what alerts watch; *node.Node implements it.
type Source interface {
	Config() *config.Config
	Snapshot() node.Status
}

// Run watches src until ctx ends. It follows configuration changes. monitor
// holds the panel's local alert rules; without it, only links that go down
// are reported.
func Run(ctx context.Context, src Source, log *slog.Logger, monitor *Monitor) {
	w := &watcher{src: src, log: log, peers: map[string]*peerState{}, monitor: monitor}
	t := time.NewTicker(checkEvery)
	defer t.Stop()
	for {
		w.step(ctx, time.Now())
		select {
		case <-ctx.Done():
			w.stopBot()
			return
		case <-t.C:
		}
	}
}

type peerState struct {
	seenUp bool
	downAt time.Time // zero while up
	told   bool      // the outage was reported
}

type watcher struct {
	monitor *Monitor
	src     Source
	log     *slog.Logger
	peers   map[string]*peerState
	queue   []Notice
	next    time.Time // no sending before this, after a failure

	conf config.Alerts
	send *sender
	bot  context.CancelFunc
	done chan struct{}
}

// Notice is one message. The webhook receives it as JSON.
type Notice struct {
	Node string    `json:"node"`
	Kind string    `json:"kind"` // peer.down, peer.up or test
	Peer string    `json:"peer,omitempty"`
	At   time.Time `json:"at"`
	// DownSeconds is how long the outage lasted, on peer.up.
	DownSeconds int64  `json:"downSeconds,omitempty"`
	Text        string `json:"text"`
}

func (w *watcher) step(ctx context.Context, now time.Time) {
	c := w.src.Config()
	if c.Alerts != w.conf {
		w.stopBot()
		w.conf, w.send = c.Alerts, nil
		if w.conf.Enabled() {
			s, err := newSender(w.conf)
			if err != nil {
				w.log.Error("alerts are off", "err", err)
			} else {
				w.send = s
				w.startBot(ctx)
			}
		}
	}
	st := w.src.Snapshot()
	for _, n := range w.observe(st, c.Node.ID, now) {
		w.queue = enqueue(w.queue, n)
	}
	if w.monitor != nil && w.send != nil {
		w.monitor.sample(c, st, now)
	}
	if w.send == nil {
		w.queue = nil
		return
	}
	for len(w.queue) > 0 && !now.Before(w.next) {
		if err := w.send.deliver(ctx, w.queue[0]); err != nil {
			w.log.Warn("alert not delivered; will retry", "err", err)
			w.next = now.Add(retryAfter)
			return
		}
		w.queue = w.queue[1:]
	}
	for w.monitor != nil && !now.Before(w.next) && ctx.Err() == nil {
		notice, ok := w.monitor.front()
		if !ok {
			break
		}
		if err := w.send.deliver(ctx, notice); err != nil {
			w.log.Warn("alert delivery failed")
			w.next = now.Add(retryAfter)
			return
		}
		w.monitor.ack(notice)
	}
}

// observe turns the peers' states into notices. A peer that has not been up
// since the start is not reported: it may not be set up yet.
func (w *watcher) observe(st node.Status, self string, now time.Time) []Notice {
	var out []Notice
	present := make(map[string]bool, len(st.Peers))
	for i := range st.Peers {
		id, up := string(st.Peers[i].ID), st.Peers[i].State == node.PeerUp
		present[id] = true
		p := w.peers[id]
		if p == nil {
			p = &peerState{}
			w.peers[id] = p
		}
		switch {
		case up:
			if p.told {
				d := now.Sub(p.downAt)
				out = append(out, Notice{Node: self, Kind: "peer.up", Peer: id, At: now, DownSeconds: int64(d.Seconds()),
					Text: fmt.Sprintf("✅ %s: لینک %s برگشت (قطعی %s)\nLink to %s is back after %s", self, id, d.Round(time.Second), id, d.Round(time.Second))})
			}
			*p = peerState{seenUp: true}
		case p.seenUp:
			if p.downAt.IsZero() {
				p.downAt = now
			}
			if !p.told && now.Sub(p.downAt) >= w.conf.After.D() {
				p.told = true
				out = append(out, Notice{Node: self, Kind: "peer.down", Peer: id, At: now,
					Text: fmt.Sprintf("🔴 %s: لینک %s قطع است\nLink to %s is down", self, id, id)})
			}
		}
	}
	for id := range w.peers {
		if !present[id] {
			delete(w.peers, id)
		}
	}
	return out
}

// Test sends one notice with the settings in a, for the panel's test button.
func Test(ctx context.Context, a config.Alerts, self string) error {
	s, err := newSender(a)
	if err != nil {
		return err
	}
	return s.deliver(ctx, Notice{Node: self, Kind: "test", At: time.Now(),
		Text: fmt.Sprintf("🔔 %s: پیام آزمایشی مارموت\nMarmot test message", self)})
}

type sender struct {
	conf   config.Alerts
	token  string
	api    string
	client *http.Client
}

func newSender(a config.Alerts) (*sender, error) {
	if !a.Enabled() {
		return nil, errors.New("alerts: no destination is set")
	}
	s := &sender{conf: a, api: strings.TrimRight(a.TelegramAPI, "/")}
	if s.api == "" {
		s.api = defaultAPI
	}
	if a.TelegramTokenFile != "" {
		raw, err := os.ReadFile(a.TelegramTokenFile)
		if err != nil {
			return nil, fmt.Errorf("alerts: read the bot token: %w", err)
		}
		s.token = strings.TrimSpace(string(raw))
		if !ValidToken(s.token) {
			return nil, errors.New("alerts: the token file does not hold a Telegram bot token")
		}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if a.Proxy != "" {
		u, err := url.Parse(a.Proxy)
		if err != nil {
			return nil, errors.New("alerts: invalid proxy")
		}
		tr.Proxy = http.ProxyURL(u)
	}
	s.client = &http.Client{Transport: tr}
	return s, nil
}

// ValidToken reports whether t has the form of a Telegram bot token.
func ValidToken(t string) bool {
	id, secret, ok := strings.Cut(t, ":")
	if _, err := strconv.ParseUint(id, 10, 64); !ok || err != nil || len(secret) < 20 || len(secret) > 100 {
		return false
	}
	return strings.Trim(secret, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") == ""
}

func (s *sender) deliver(ctx context.Context, n Notice) error {
	var errs []error
	if s.token != "" {
		errs = append(errs, s.telegram(ctx, "sendMessage", requestTimeout, map[string]any{"chat_id": s.conf.TelegramChatID, "text": n.Text}, nil))
	}
	if s.conf.WebhookURL != "" {
		errs = append(errs, s.post(ctx, s.conf.WebhookURL, requestTimeout, n, nil))
	}
	return errors.Join(errs...)
}

func (s *sender) telegram(ctx context.Context, method string, timeout time.Duration, body, answer any) error {
	if err := s.post(ctx, s.api+"/bot"+s.token+"/"+method, timeout, body, answer); err != nil {
		// Errors of net/http contain the URL, and with it the token.
		return fmt.Errorf("telegram: %s", strings.ReplaceAll(err.Error(), s.token, "<token>"))
	}
	return nil
}

func (s *sender) post(ctx context.Context, to string, timeout time.Duration, body, answer any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, to, bytes.NewReader(raw))
	if err != nil {
		return errors.New("invalid address")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("answered %s", resp.Status)
	}
	if answer != nil {
		return json.Unmarshal(data, answer)
	}
	return nil
}

func (w *watcher) startBot(ctx context.Context) {
	if w.send.token == "" || !w.conf.TelegramCommands {
		return
	}
	ctx, w.bot = context.WithCancel(ctx)
	w.done = make(chan struct{})
	go func(s *sender, done chan struct{}) {
		defer close(done)
		s.answerCommands(ctx, w.src, w.log)
	}(w.send, w.done)
}

func (w *watcher) stopBot() {
	if w.bot != nil {
		w.bot()
		<-w.done
		w.bot = nil
	}
}

// answerCommands polls for messages. Only the configured chat is answered,
// and the commands only read.
func (s *sender) answerCommands(ctx context.Context, src Source, log *slog.Logger) {
	type update struct {
		ID      int64 `json:"update_id"`
		Message struct {
			Text string `json:"text"`
			Date int64  `json:"date"`
			Chat struct {
				ID int64 `json:"id"`
			} `json:"chat"`
		} `json:"message"`
	}
	var offset int64
	for ctx.Err() == nil {
		var got struct {
			Result []update `json:"result"`
		}
		err := s.telegram(ctx, "getUpdates", pollTimeout+requestTimeout, map[string]any{
			"offset": offset, "timeout": int(pollTimeout.Seconds()), "allowed_updates": []string{"message"}}, &got)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Debug("telegram poll failed", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(retryAfter):
			}
			continue
		}
		for i := range got.Result {
			u := &got.Result[i]
			offset = max(offset, u.ID+1)
			if u.Message.Chat.ID != s.conf.TelegramChatID || time.Since(time.Unix(u.Message.Date, 0)) > 5*time.Minute {
				continue
			}
			text := "/status"
			if cmd, _, _ := strings.Cut(strings.TrimSpace(u.Message.Text), "@"); cmd == "/status" {
				text = Summary(src.Snapshot())
			}
			if err := s.telegram(ctx, "sendMessage", requestTimeout, map[string]any{"chat_id": s.conf.TelegramChatID, "text": text}, nil); err != nil {
				log.Debug("telegram answer failed", "err", err)
			}
		}
	}
}

// Summary is the answer to /status.
func Summary(st node.Status) string {
	var b strings.Builder
	peers := append([]node.PeerStatus(nil), st.Peers...)
	sort.Slice(peers, func(i, j int) bool { return peers[i].ID < peers[j].ID })
	for i := range peers {
		p := &peers[i]
		mark := "🔴"
		if p.State == node.PeerUp {
			mark = "🟢"
		}
		streams, paths := 0, 0
		for j := range p.Sessions {
			streams += p.Sessions[j].Streams
			paths += len(p.Sessions[j].Paths)
		}
		fmt.Fprintf(&b, "%s %s: %d lanes, %d connections, ↑%s ↓%s\n", mark, p.ID, paths, streams, size(p.BytesSent), size(p.BytesRecv))
	}
	if b.Len() == 0 {
		return "no peers"
	}
	return b.String()
}

func size(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	v, i := float64(n)/unit, 0
	for v >= unit && i < 4 {
		v /= unit
		i++
	}
	return fmt.Sprintf("%.1f %ciB", v, "KMGTP"[i])
}
