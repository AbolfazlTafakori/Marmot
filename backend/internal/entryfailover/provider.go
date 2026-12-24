package entryfailover

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"marmot/internal/config"
)

const (
	cloudflareAPI  = "https://api.cloudflare.com/client/v4"
	requestTimeout = 10 * time.Second
	maxAnswer      = 1 << 20
	recordTTL      = 60 // seconds; the lowest Cloudflare takes on every plan
)

type provider struct {
	conf   config.EntryFailover
	token  string
	api    string
	client *http.Client
	id     string // of the record, once read
}

// newProvider reads the token each time, so a replaced one takes effect.
func newProvider(c config.EntryFailover) (*provider, error) {
	p := &provider{conf: c, api: strings.TrimRight(c.CloudflareAPI, "/")}
	if p.api == "" {
		p.api = cloudflareAPI
	}
	if c.CloudflareTokenFile != "" {
		raw, err := os.ReadFile(c.CloudflareTokenFile)
		if err != nil {
			return nil, fmt.Errorf("read the Cloudflare token: %w", err)
		}
		if p.token = strings.TrimSpace(string(raw)); p.token == "" || strings.ContainsAny(p.token, " \t\r\n") {
			return nil, errors.New("the Cloudflare token file does not hold one token")
		}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DisableKeepAlives = true // one or two requests in minutes
	if c.Proxy != "" {
		u, err := url.Parse(c.Proxy)
		if err != nil {
			return nil, errors.New("invalid proxy")
		}
		tr.Proxy = http.ProxyURL(u)
	}
	p.client = &http.Client{Transport: tr, Timeout: requestTimeout}
	return p, nil
}

func (p *provider) recordType() string {
	if a, err := netip.ParseAddr(p.conf.Entries[0].Address); err == nil && a.Is6() {
		return "AAAA"
	}
	return "A"
}

// read returns the address the name has, "" if only a webhook is set.
func (p *provider) read(ctx context.Context) (string, error) {
	if p.token == "" {
		return "", nil
	}
	var got []struct {
		ID      string `json:"id"`
		Content string `json:"content"`
	}
	q := url.Values{"type": {p.recordType()}, "name": {p.conf.Name}}
	if err := p.cloudflare(ctx, http.MethodGet, "?"+q.Encode(), nil, &got); err != nil {
		return "", err
	}
	if len(got) != 1 {
		return "", fmt.Errorf("%d %s records named %s, want exactly one", len(got), p.recordType(), p.conf.Name)
	}
	p.id = got[0].ID
	return got[0].Content, nil
}

func (p *provider) write(ctx context.Context, to config.FailoverEntry, from string) error {
	if p.token != "" {
		if p.id == "" {
			if _, err := p.read(ctx); err != nil {
				return err
			}
		}
		// Whether Cloudflare proxies the name stays as the operator set it.
		body, err := json.Marshal(map[string]any{"content": to.Address, "ttl": recordTTL})
		if err != nil {
			return err
		}
		if err := p.cloudflare(ctx, http.MethodPatch, "/"+url.PathEscape(p.id), body, nil); err != nil {
			return err
		}
	}
	if p.conf.WebhookURL == "" {
		return nil
	}
	m := Move{Kind: "entry.failover", Name: p.conf.Name, Peer: to.PeerID, From: from, To: to.Address, At: time.Now().UTC()}
	_, err := p.do(ctx, http.MethodPost, p.conf.WebhookURL, m.body(), "")
	return err
}

func (p *provider) cloudflare(ctx context.Context, method, path string, body []byte, result any) error {
	raw, err := p.do(ctx, method, p.api+"/zones/"+url.PathEscape(p.conf.CloudflareZone)+"/dns_records"+path, body, p.token)
	var ans struct {
		Success bool `json:"success"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Result json.RawMessage `json:"result"`
	}
	if jerr := json.Unmarshal(raw, &ans); jerr == nil && len(ans.Errors) > 0 {
		return fmt.Errorf("cloudflare: %s", ans.Errors[0].Message)
	}
	if err != nil {
		return fmt.Errorf("cloudflare: %w", err)
	}
	if !ans.Success {
		return errors.New("cloudflare: unexpected answer")
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(ans.Result, result)
}

func (p *provider) do(ctx context.Context, method, to string, body []byte, bearer string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, to, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("invalid address")
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return raw, fmt.Errorf("answered %s", resp.Status)
	}
	return raw, nil
}
