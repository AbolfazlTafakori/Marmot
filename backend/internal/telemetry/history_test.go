package telemetry

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
)

func TestBoundedMaskedLogHistory(t *testing.T) {
	lv := new(slog.LevelVar)
	logger, h := NewLogger(io.Discard, lv, slog.LevelWarn)
	h.SetNodeIPs([]string{"10.1.1.5"})
	ch, cancel := h.Subscribe()
	defer cancel()
	logger.Debug("hidden")
	logger.Info("load key: open /etc/marmot/node.key: permission denied", "token", "hidden")
	logger.Warn("10.1.1.5 10.1.1.6 [2001:db8::ab]:8888 mask=hidden token hidden Bearer hidden marmot://hidden mm_hidden private_key=hidden password: hidden", "err", "api.tls_key: open /etc/x.pem: permission denied")
	if (<-ch).Level != "WARN" {
		t.Fatal("info forwarded")
	}
	b, _ := json.Marshal(h.ReadLogs("", 0))
	out := string(b)
	if strings.Contains(out, "hidden") || strings.Contains(out, "10.1.1.6") || strings.Contains(out, "::ab") || !strings.Contains(out, "10.1.1.5") || strings.Count(out, "permission denied") != 2 {
		t.Fatal("redaction or diagnostics")
	}
	lv.Set(slog.LevelDebug)
	for i := 0; i < 2500; i++ {
		logger.Debug("sample")
	}
	page := h.ReadLogs("", 1)
	if len(page.Records) != 2000 || page.Lost != 501 || page.Through != 2502 {
		t.Fatal(page.Lost, len(page.Records), page.Through)
	}
	for i := 0; i < 1000; i++ {
		logger.Warn(strings.Repeat("x", 9200))
	}
	page = h.ReadLogs(page.Epoch, 0)
	size := 0
	for _, r := range page.Records {
		size += len(r)
		if len(r) > maxRecord || !json.Valid(r) {
			t.Fatal("bad record")
		}
	}
	if size > maxBytes || len(page.Records) >= 1000 {
		t.Fatal("byte limit")
	}
}
