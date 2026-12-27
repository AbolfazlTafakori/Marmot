package entryfailover

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"time"

	"marmot/internal/config"
)

// PresentTXT creates a separate TXT record, then removes only that record.
func PresentTXT(ctx context.Context, zone, file, name, value string) (func(), error) {
	st, err := os.Lstat(file)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 4096 || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return nil, errors.New("private token file required")
	}
	p, err := newProvider(config.EntryFailover{CloudflareZone: zone, CloudflareTokenFile: file})
	if err != nil {
		return nil, errors.New("token unavailable")
	}
	return p.presentRecord(ctx, name, value, 25*time.Second)
}
func (p *provider) presentRecord(ctx context.Context, name, value string, delay time.Duration) (func(), error) {
	body, _ := json.Marshal(map[string]any{"type": "TXT", "name": name, "content": value, "ttl": 60})
	var reply struct {
		ID string `json:"id"`
	}
	if p.cloudflare(ctx, http.MethodPost, "", body, &reply) != nil || reply.ID == "" {
		return nil, errors.New("TXT creation failed")
	}
	cleanup := func() {
		clearCtx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		_ = p.cloudflare(clearCtx, http.MethodDelete, "/"+url.PathEscape(reply.ID), nil, nil)
	}
	select {
	case <-ctx.Done():
		cleanup()
		return nil, ctx.Err()
	case <-time.After(delay):
		return cleanup, nil
	}
}
