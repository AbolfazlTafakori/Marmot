package telemetry

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	maxRecords = 2000
	maxBytes   = 2 << 20
	maxRecord  = 8192
)

type logSlot struct {
	seq  uint64
	data json.RawMessage
}
type history struct {
	writers    sync.Mutex
	slots      [maxRecords]atomic.Pointer[logSlot]
	start, end atomic.Uint64
	size       int
	nodes      atomic.Pointer[map[netip.Addr]bool]
	epoch      string
}

// LogBatch is a bounded snapshot of recent log records.
type LogBatch struct {
	Epoch   string            `json:"epoch"`
	Through uint64            `json:"through"`
	Lost    uint64            `json:"lost"`
	Records []json.RawMessage `json:"records"`
}

// SetNodeIPs updates the set of known node addresses.
func (h *LogHub) SetNodeIPs(addrs []string) {
	m := map[netip.Addr]bool{}
	for _, s := range addrs {
		if a, e := netip.ParseAddr(s); e == nil {
			m[a.Unmap()] = true
		}
	}
	h.history.nodes.Store(&m)
}

func privateField(k string) bool {
	switch k {
	case "peer", "tunnel", "seq", "component", "id", "level", "err", "error", "transport", "path", "node", "time":
		return false
	}
	for _, part := range []string{"key", "password", "passwd", "passphrase", "mask", "token", "secret", "cookie", "authorization", "credential", "webhook", "رمز", "توکن", "کلید"} {
		if strings.Contains(k, part) {
			return true
		}
	}
	return false
}

var secretAssignment = regexp.MustCompile(`(?i)([\w.-]*(?:key|password|passwd|passphrase|mask|token|secret|cookie|authorization|credential|webhook|رمز|توکن|کلید)["']?\s*[:=]\s*)(?:Bearer\s+[^\s,;]+|"(?:\\.|[^"\\])*"|'[^']*'|[^\s,;]+)`)
var credential = regexp.MustCompile(`(?i)(?:\bBearer\s+[^\s,;]+|marmot://[^\s"']+|\bmm_[\w.-]+|\b(?:token|mask|password|passwd|secret|passphrase)\s+(?:"[^"]*"|'[^']*'|[^\s,;:=]+))`)

// The path, query and user info of a URL often are its credential (chat
// webhooks, proxies). The host is enough to diagnose a failed call.
var urlText = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)(?:[^\s/?#@"']*@)?([^\s/?#@"']+)([/?#][^\s"']*)?`)
var ipv4Text = regexp.MustCompile(`(?:[0-9]{1,3}\.){3}[0-9]{1,3}`)

// A run with two or more colons, with the word it starts in ("peer:…"). It
// may be an IPv6 address, a time, a MAC address or none of these. A full stop
// is part of it only inside the dotted tail of an IPv4-mapped address.
var ipv6Text = regexp.MustCompile(`\w*(?::[0-9a-fA-F]*(?:\.[0-9]+)*){2,}`)

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// Scrub removes sensitive values from log text.
func (h *LogHub) Scrub(s string) string {
	if len(s) > 32768 || strings.Contains(s, "PRIVATE KEY-----") {
		return "…"
	}
	if len(s) < 3 {
		return s
	}
	if strings.Contains(s, "://") && !strings.Contains(s, "marmot://") {
		s = urlText.ReplaceAllStringFunc(s, func(v string) string {
			m := urlText.FindStringSubmatch(v)
			if len(m[3]) > 1 {
				m[3] = "/…"
			}
			return m[1] + m[2] + m[3]
		})
	}
	lower := strings.ToLower(s)
	if !strings.ContainsAny(lower, ".:=") && !strings.Contains(lower, "mm_") && !strings.Contains(lower, "bearer") && !privateField(lower) {
		return s
	}
	if strings.ContainsAny(s, "=:") && privateField(lower) {
		s = secretAssignment.ReplaceAllStringFunc(s, func(v string) string {
			p := secretAssignment.FindStringSubmatch(v)[1]
			if strings.HasSuffix(strings.TrimSpace(p), ":") {
				switch v[len(p):] {
				case "open", "permission", "invalid", "missing", "mismatch", "unknown", "unsupported", "expected", "malformed", "failed":
					return v
				}
			}
			return p + "…"
		})
	}
	if (strings.ContainsAny(s, " \t\n") && (privateField(lower) || strings.Contains(lower, "bearer"))) || strings.Contains(lower, "mm_") || strings.Contains(lower, "marmot://") {
		s = credential.ReplaceAllString(s, "…")
	}
	if !strings.ContainsAny(s, ".:") {
		return s
	}
	ips := h.history.nodes.Load()
	s = ipv6Text.ReplaceAllStringFunc(s, func(v string) string { return maskIPv6(v, ips) })
	return ipv4Text.ReplaceAllStringFunc(s, func(v string) string {
		if a, err := netip.ParseAddr(v); err == nil {
			return maskAddr(v, a, ips)
		}
		return v
	})
}

// maskIPv6 masks the address in v, leaving what stands around it: a label
// ("peer:"), the word it runs into ("node2001:"), a port or a full stop. v is
// returned unchanged if it holds no IPv6 address.
func maskIPv6(v string, ips *map[netip.Addr]bool) string {
	// ":::443" is every interface and a port, with nothing to hide.
	if port, ok := strings.CutPrefix(v, ":::"); ok && strings.Trim(strings.TrimSuffix(port, ":"), "0123456789") == "" && port != "" {
		return v
	}
	for _, start := range addressStarts(v) {
		addr, a, ok := parseIPv6At(v[start:])
		if ok {
			return v[:start] + maskAddr(addr, a, ips) + v[start+len(addr):]
		}
	}
	return v
}

// addressStarts lists where an address may begin in v, the likeliest first:
// at the start, inside the first word when that is not a group by itself, and
// after each colon.
func addressStarts(v string) []int {
	starts := []int{0}
	word := max(strings.IndexByte(v, ':'), 0)
	for n := min(4, word-1); n > 0; n-- {
		tail := v[word-n : word]
		// Letters alone are more often the end of a name ("std::") than a group.
		if strings.Trim(tail, "0123456789abcdefABCDEF") == "" && (n == 4 || strings.ContainsAny(tail, "0123456789")) {
			starts = append(starts, word-n)
		}
	}
	for i := range len(v) {
		if v[i] == ':' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

// parseIPv6At reads the IPv6 address that s begins with, if one does: all of
// s, s without a closing colon, or s up to its first full stop.
func parseIPv6At(s string) (string, netip.Addr, bool) {
	forms := []string{s, strings.TrimSuffix(s, ":")}
	// A dotted IPv4 address is left to its own pass rather than cut in two.
	if head, _, dotted := strings.Cut(s, "."); dotted && !ipv4Text.MatchString(s) {
		forms = append(forms, head)
	}
	for _, form := range forms {
		if a, err := netip.ParseAddr(form); err == nil && a.Is6() {
			return form, a, true
		}
	}
	return "", netip.Addr{}, false
}

// maskAddr hides the host part of a, written as text, unless it is one of the
// configured nodes.
func maskAddr(text string, a netip.Addr, ips *map[netip.Addr]bool) string {
	a = a.Unmap()
	if ips != nil && (*ips)[a] {
		return text
	}
	if a.Is4() {
		return a.String()[:strings.LastIndexByte(a.String(), '.')] + ".…"
	}
	return netip.PrefixFrom(a, 112).Masked().Addr().String() + "/112"
}

func (h *LogHub) record(r LogRecord, warn bool) {
	r.Message = clip(h.Scrub(r.Message), 3072)
	for key, v := range r.Attrs {
		if len(key) > 100 || privateField(strings.ToLower(key)) || (strings.ContainsAny(key, ".: =") || strings.Contains(key, "mm_")) && h.Scrub(key) != key {
			delete(r.Attrs, key)
			continue
		}
		switch x := v.(type) {
		case string:
			r.Attrs[key] = clip(h.Scrub(x), 1024)
		case nil, int, int64, uint64, bool, time.Duration:
		case float64:
			r.Attrs[key] = fmt.Sprint(x)
		default:
			r.Attrs[key] = "…"
		}
	}
	if warn {
		h.publish(r)
	}
	q := &h.history
	q.writers.Lock()
	defer q.writers.Unlock()
	n := q.end.Load() + 1
	b, _ := json.Marshal(struct {
		Seq uint64 `json:"seq"`
		LogRecord
	}{n, r})
	if len(b) > maxRecord || len(b) == 0 {
		r.Message = clip(r.Message, 800) + "…"
		r.Attrs = nil
		b, _ = json.Marshal(struct {
			Seq uint64 `json:"seq"`
			LogRecord
		}{n, r})
	}
	first := q.start.Load()
	if first == 0 {
		first = 1
	}
	for n-first >= maxRecords || q.size+len(b) > maxBytes {
		old := q.slots[first%maxRecords].Swap(nil)
		q.size -= len(old.data)
		first++
	}
	q.size += len(b)
	q.slots[n%maxRecords].Store(&logSlot{n, b})
	q.start.Store(first)
	q.end.Store(n)
}

// ReadLogs returns a snapshot without holding the writer mutex during serialization or socket backpressure.
func (h *LogHub) ReadLogs(epoch string, after uint64) LogBatch {
	q := &h.history
	end := q.end.Load()
	if epoch != "" && epoch != q.epoch || after > end {
		after = 0
	}
	out := LogBatch{Epoch: q.epoch, Through: end, Records: []json.RawMessage{}}
	first := q.start.Load()
	if first > after+1 {
		out.Lost = first - after - 1
		after = first - 1
	}
	for i := after + 1; i <= end; i++ {
		item := q.slots[i%maxRecords].Load()
		if item == nil || item.seq != i {
			out.Lost++
			continue
		}
		out.Records = append(out.Records, item.data)
	}
	return out
}
