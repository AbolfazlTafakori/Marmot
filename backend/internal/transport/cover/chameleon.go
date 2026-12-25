package cover

import "math/rand/v2"

// A skin is one telemetry-agent disguise for an HTTP-Cover connection: the
// request line, user agent and content type of a real log or metric shipper.
// With the chameleon option every connection picks one at random, so repeated
// lanes to the same server do not share a single fingerprint a DPI box can
// count. Both ends carry the same list, so the server accepts any of them; the
// body framing (base64 NDJSON) is identical across skins, so only the visible
// decoration changes.
type skin struct {
	userAgent, contentType, path string
}

var skins = []skin{
	{"fluent-bit/3.1.9", "application/x-ndjson", "/v1/logs"},
	{"Vector/0.40.0", "application/x-ndjson", "/events"},
	{"filebeat/8.14.3", "application/json", "/_bulk"},
	{"logstash/8.14.0", "application/x-ndjson", "/ingest"},
	{"otelcol-contrib/0.106.0", "application/json", "/v1/logs"},
	{"promtail/3.1.0", "application/json", "/loki/api/v1/push"},
	{"datadog-agent/7.55.0", "application/json", "/api/v2/logs"},
}

// pickSkin chooses a disguise for one connection.
func pickSkin() skin { return skins[rand.IntN(len(skins))] } //nolint:gosec // cover selection, not a secret

// matchSkin reports the skin a request fits, or false. The server uses it to
// accept any disguise without a shared per-connection secret.
func matchSkin(path, contentType string) (skin, bool) {
	for _, s := range skins {
		if s.path == path && s.contentType == contentType {
			return s, true
		}
	}
	return skin{}, false
}
