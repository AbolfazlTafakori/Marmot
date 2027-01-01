package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type certPlan struct {
	Domain   string    `json:"domain"`
	Method   string    `json:"method"`
	Zone     string    `json:"zone,omitempty"`
	Enabled  bool      `json:"enabled"`
	File     string    `json:"file,omitempty"`
	Expires  time.Time `json:"expires"`
	Next     time.Time `json:"next"`
	Error    string    `json:"error,omitempty"`
	Attempts int       `json:"attempts"`
	Staged   string    `json:"staged,omitempty"`
}
type certificateBook struct {
	mu    sync.Mutex
	work  sync.Mutex
	plans map[string]certPlan
	dir   string
}

func (b *certificateBook) init(dir string) {
	b.dir = filepath.Join(dir, "acme")
	data, err := os.ReadFile(filepath.Join(b.dir, "plans.json"))
	if err == nil {
		var plans map[string]certPlan
		if json.Unmarshal(data, &plans) == nil {
			b.plans = plans
		}
	}
	for name := range b.plans {
		p := b.plans[name]
		if p.Enabled && p.Error != "" && p.Next.IsZero() && p.Expires.After(time.Now()) {
			p.retry(time.Now(), time.Time{})
			b.plans[name] = p
		}
	}
	if b.plans == nil {
		b.plans = map[string]certPlan{}
	}
}
func (b *certificateBook) save(p certPlan) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.plans[p.Domain] = p
	raw, _ := json.Marshal(b.plans)
	return writeFileAtomic(filepath.Join(b.dir, "plans.json"), raw) == nil
}
func validCertPlan(p certPlan) bool {
	if len(p.Domain) > 200 || !strings.Contains(p.Domain, ".") || net.ParseIP(p.Domain) != nil {
		return false
	}
	for _, l := range strings.Split(p.Domain, ".") {
		if len(l) > 63 || !regexp.MustCompile("^[a-z0-9]([a-z0-9-]*[a-z0-9])?$").MatchString(l) {
			return false
		}
	}
	return p.Method == "http-01" && p.Zone == "" || p.Method == "dns-01" && regexp.MustCompile("^[a-fA-F0-9]{32}$").MatchString(p.Zone)
}
func (s *Server) obtainLocal(ctx context.Context, p certPlan, stage bool, retryAt *time.Time) ([]byte, time.Time, string) {
	if !validCertPlan(p) {
		return nil, time.Time{}, "invalid"
	}
	dir := s.certificates.dir
	if os.MkdirAll(dir, 0700) != nil {
		return nil, time.Time{}, "storage"
	}
	directory := liveDirectory
	if stage {
		directory = stageDirectory
	}
	if p.Method == "http-01" {
		if collision(s.cfg.Node.Config(), -1, 80, 80) != nil {
			return nil, time.Time{}, "port80"
		}
		ln, e := net.Listen("tcp", ":80") //nolint:gosec // HTTP-01 requires a public port 80. The probe is closed immediately.
		if e != nil {
			return nil, time.Time{}, "port80"
		}
		_ = ln.Close()
	} else if _, err := os.Stat(filepath.Join(dir, "cloudflare.token")); err != nil {
		return nil, time.Time{}, "token"
	}
	issuer := certificateIssuer{directory: directory, folder: dir, httpAddress: ":80", retryAt: retryAt}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	return issuer.obtain(ctx, p, stage)
}
func renewalJitter(seconds int64) time.Duration {
	n, err := rand.Int(rand.Reader, big.NewInt(seconds))
	if err != nil {
		return 0
	}
	return time.Duration(n.Int64()) * time.Second
}

func (s *Server) renew(ctx context.Context, p certPlan) certPlan {
	b := &s.certificates
	var retryAt time.Time
	data, end, problem := s.obtainLocal(ctx, p, false, &retryAt)
	file := filepath.Join(b.dir, p.Domain+".pem")
	if problem == "" && writeFileAtomic(file, data) != nil {
		problem = "storage"
	}
	p.Error = problem
	if problem == "" {
		p.File = file
		p.Expires = end
		p.Attempts = 0
		p.Enabled = true
		p.Next = end.Add(-30 * 24 * time.Hour).Add(renewalJitter(21600))
		if p.Next.Before(time.Now()) {
			p.Next = time.Now().Add(12 * time.Hour)
		}
	} else {
		p.Attempts = min(max(p.Attempts, 0), 10000) + 1
		p.retry(s.now(), retryAt)
	}
	s.AlertMonitor.Renewal(p.Domain, problem != "", s.now())
	return p
}
func (p *certPlan) retry(now, issuer time.Time) {
	p.Next = time.Time{}
	if p.Error == "token" || p.Error == "invalid" || (!p.Enabled && p.Error != "rate_limited") {
		return
	}
	interval := time.Hour << min(max(p.Attempts, 1), 5)
	interval = min(interval, 24*time.Hour-30*time.Minute) + renewalJitter(1800)
	next := now.Add(interval)
	if p.Enabled && next.After(p.Expires) {
		next = p.Expires.Add(-time.Minute)
	}
	if issuer.After(next) {
		next = issuer
	}
	if next.After(now) && (p.Expires.IsZero() || next.Before(p.Expires)) {
		p.Next = next
	}
}

func (s *Server) certLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	b := &s.certificates
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if !b.work.TryLock() {
				continue
			}
			b.mu.Lock()
			var p certPlan
			for vIndex := range b.plans {
				v := b.plans[vIndex]
				if v.Enabled && !v.Next.IsZero() && !v.Next.After(now) && v.Expires.After(now) {
					p = v
					break
				}
			}
			b.mu.Unlock()
			if p.Domain != "" {
				if !b.save(s.renew(ctx, p)) {
					s.log.Warn("certificate schedule write failed")
				}
			}
			b.work.Unlock()
		}
	}
}
func (s *Server) certificatePanel(w http.ResponseWriter, r *http.Request, a *authCtx) {
	w, send := holdReply(w)
	defer send() // after the unlocks
	b := &s.certificates
	if r.Method == "POST" {
		var req struct {
			Domain, Method, Zone, Action string
			Consent                      bool
		}
		raw, ok := readBody(w, r, sharedBodyLimit)
		if !ok {
			return
		}
		if !sharedDecode(raw, &req) {
			writeError(w, 422, "operation", "unexpected certificate parameter")
			return
		}
		if !b.work.TryLock() {
			writeError(w, 409, "busy", "certificate operation in progress")
			return
		}
		defer b.work.Unlock()
		p := certPlan{Domain: strings.ToLower(strings.TrimSpace(req.Domain)), Method: req.Method, Zone: req.Zone}
		b.mu.Lock()
		old := b.plans[p.Domain]
		b.mu.Unlock()
		if req.Action == "disable" && old.Domain != "" {
			p = old
			p.Enabled = false
			p.Next = time.Time{}
			p.Staged = ""
		} else {
			if !req.Consent || !validCertPlan(p) {
				writeError(w, 422, "consent", "verify domain, challenge and consent")
				return
			}
			tag := p.Method + "." + p.Zone
			switch req.Action {
			case "stage":
				_, _, problem := s.obtainLocal(r.Context(), p, true, nil)
				if problem != "" {
					writeError(w, 422, problem, "staging validation failed")
					return
				}
				if old.Domain != "" {
					p = old
				}
				p.Staged = tag
			case "issue":
				if old.Error == "rate_limited" && old.Next.After(s.now()) {
					writeError(w, 429, "rate_limited", "issuer cooldown")
					return
				}
				if old.Staged != tag {
					writeError(w, 409, "stage_required", "complete staging first")
					return
				}
				p.Staged = tag
				p.File = old.File
				p.Expires = old.Expires
				p.Enabled = old.Enabled
				p.Attempts = old.Attempts
				next := s.renew(r.Context(), p)
				if next.Error != "" && old.Enabled {
					old.Error = next.Error
					old.Next = next.Next
					old.Attempts = next.Attempts
					p = old
				} else {
					p = next
				}
			default:
				writeError(w, 422, "operation", "unknown certificate action")
				return
			}
		}
		if !b.save(p) {
			writeError(w, 500, "storage", "schedule not saved")
			return
		}
		s.audit(r, a, "certificate."+req.Action, p.Domain)
		if req.Action == "issue" && p.Error != "" {
			writeError(w, 422, p.Error, "issuance failed")
			return
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	writeJSON(w, 200, map[string]any{"plans": b.plans})
}
