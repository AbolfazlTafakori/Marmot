package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"

	"marmot/internal/config"
	"marmot/internal/store"
)

type restartBook struct {
	mu            sync.Mutex
	running       config.API
	metrics, path string
	busy          bool
	waiting       string
	waitUntil     time.Time
	jobs          map[string]restartJob
	started       time.Time
}
type restartJob struct {
	Hours   int       `json:"hours"`
	Daily   string    `json:"daily"`
	Zone    string    `json:"zone"`
	Next    time.Time `json:"next"`
	Last    time.Time `json:"last"`
	Result  string    `json:"result"`
	Retry   int       `json:"retry"`
	RetryAt time.Time `json:"retryAt"`
}

func (s *Server) initRestarts() {
	b := &s.restarts
	cur := s.cfg.Node.Config()
	b.running = cur.API
	b.metrics = cur.Telemetry.MetricsListen
	b.started = s.now()
	b.path = filepath.Join(cur.API.DataDir, "panel-restarts.json")
	b.jobs = map[string]restartJob{}
	var jobs map[string]restartJob
	if data, e := os.ReadFile(b.path); e == nil && json.Unmarshal(data, &jobs) == nil {
		for id := range jobs {
			j := jobs[id]
			if !j.valid() {
				continue
			}
			if !j.Next.After(b.started) {
				j.Next = j.next(b.started)
			}
			j.Retry = 0
			j.RetryAt = time.Time{}
			b.jobs[id] = j
		}
	}
}
func (b *restartBook) save() error {
	raw, e := json.Marshal(b.jobs)
	if e != nil {
		return e
	}
	return writeFileAtomic(b.path, raw)
}
func (j restartJob) valid() bool {
	if j.Hours < 0 || j.Hours > 87600 {
		return false
	}
	if j.Daily == "" {
		return true
	}
	if j.Hours != 0 || j.Zone == "" || j.Zone == "Local" {
		return false
	}
	_, e := time.LoadLocation(j.Zone)
	d, e2 := time.Parse("15:04", j.Daily)
	return e == nil && e2 == nil && d.Format("15:04") == j.Daily
}

// Select the first occurrence of a repeated minute. In a spring gap use
// the first representable minute after the requested wall time.
func (j restartJob) next(now time.Time) time.Time {
	if j.Hours > 0 {
		return now.Add(time.Duration(j.Hours) * time.Hour).UTC()
	}
	if j.Daily == "" {
		return time.Time{}
	}
	loc, _ := time.LoadLocation(j.Zone)
	local := now.In(loc)
	d, _ := time.Parse("15:04", j.Daily)
	want := d.Hour()*60 + d.Minute()
	for day := 0; day < 3; day++ {
		target := time.Date(local.Year(), local.Month(), local.Day()+day, 12, 0, 0, 0, loc)
		for at := target.Add(-15 * time.Hour); at.Before(target.Add(15 * time.Hour)); at = at.Add(time.Minute) {
			if at.YearDay() != target.YearDay() || at.Hour()*60+at.Minute() < want {
				continue
			}
			if at.After(now) {
				return at.UTC()
			}
			break
		}
	}
	return time.Time{}
}

func (s *Server) preflight(r *http.Request) (string, error) {
	if err := s.accessBlocked(); err != nil {
		return "", err
	}
	l, e := config.LoadFile(s.cfg.ConfigPath)
	if e != nil {
		return "", badSetting("invalid disk configuration")
	}
	cfg := l.Config
	y := cfg.API
	b := &s.restarts
	a, err := netip.ParseAddrPort(y.Listen)
	if err != nil || a.Port() == 0 {
		return "", badSetting("invalid listen address")
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = strings.Trim(r.Host, "[]")
	}
	scheme := "http"
	if y.TLSCert != "" {
		leaf, e := inspectPair(y.TLSCert, y.TLSKey, true)
		if e != nil {
			return "", e
		}
		scheme = "https"
		if leaf.VerifyHostname(host) != nil {
			for _, n := range leaf.DNSNames {
				if !strings.Contains(n, "*") {
					host = n
					break
				}
			}
			if leaf.VerifyHostname(host) != nil && len(leaf.IPAddresses) > 0 {
				host = leaf.IPAddresses[0].String()
			}
		}
	} else if !a.Addr().Unmap().IsLoopback() && (y.Listen != b.running.Listen || y.TLSCert != b.running.TLSCert || y.TLSKey != b.running.TLSKey) {
		return "", badSetting("public panel requires TLS")
	}
	var probes []net.Listener
	defer func() {
		for _, probe := range probes {
			_ = probe.Close()
		}
	}()
	for _, p := range []struct{ name, old, next string }{{"listen", b.running.Listen, y.Listen}, {"metrics_listen", b.metrics, cfg.Telemetry.MetricsListen}} {
		if p.next == "" || p.old == p.next || heldByPanel(p.old, p.next) {
			continue
		}
		ln, e := net.Listen("tcp", p.next)
		if e != nil {
			return "", badSetting(p.name + " unavailable")
		}
		probes = append(probes, ln)
	}
	f, e := os.CreateTemp(y.DataDir, ".write-check-")
	if e != nil {
		return "", badSetting("data_dir not writable")
	}
	_ = f.Close()
	if os.Remove(f.Name()) != nil {
		return "", badSetting("data_dir cleanup failed")
	}
	return scheme + "://" + net.JoinHostPort(host, fmt.Sprint(a.Port())) + strings.TrimSuffix(y.BasePath, "/") + "/", nil
}
func loopbackListen(addr string) bool {
	a, err := netip.ParseAddrPort(addr)
	return err == nil && a.Addr().Unmap().IsLoopback()
}
func (s *Server) serviceRestart(w http.ResponseWriter, r *http.Request, a *authCtx) {
	w, send := holdReply(w)
	defer send() // after the unlocks
	available := s.cfg.Restart != nil
	if r.Method == "GET" {
		writeJSON(w, 200, map[string]any{"supervised": available, "started": s.restarts.started})
		return
	}
	if !available {
		writeError(w, 409, "no_supervisor", "manual restart required")
		return
	}
	var input struct {
		Confirm bool `json:"confirm"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	s.cfgMu.Lock() // only once the body is complete
	defer s.cfgMu.Unlock()
	url, err := s.preflight(r)
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	if input.Confirm {
		if s.restarts.busy {
			writeError(w, 409, "pending", "restart pending")
			return
		}
		s.restarts.busy = true
		s.audit(r, a, "node.restart", "local")
	}
	writeJSON(w, 200, map[string]any{"insecure": strings.HasPrefix(url, "http://") && !loopbackListen(s.restarts.running.Listen), "panelURL": url, "confirmed": input.Confirm, "started": s.restarts.started})
	if input.Confirm {
		time.AfterFunc(500*time.Millisecond, s.cfg.Restart)
	}
}

func (s *Server) jobState(id string) (exists, on, other bool) {
	vRows := s.cfg.Node.Tunnels()
	for vIndex := range vRows {
		v := &vRows[vIndex]
		if v.ID == id {
			exists = true
			on = v.Enabled
		} else if v.Enabled && v.ReadyMembers > 0 {
			other = true
		}
	}
	tRows := s.cfg.Node.Config().Tunnels
	for tIndex := range tRows {
		t := &tRows[tIndex]
		if t.ID == id && t.Enabled != nil && !*t.Enabled {
			on = false
		}
	}
	return
}
func (s *Server) restartTunnel(w http.ResponseWriter, r *http.Request, a *authCtx) {
	w, send := holdReply(w)
	defer send() // after the unlocks
	b := &s.restarts
	id := r.PathValue("tunnelId")
	var p struct {
		Hours   int    `json:"hours"`
		Daily   string `json:"daily"`
		Zone    string `json:"zone"`
		Confirm bool   `json:"confirm"`
	}
	if r.Method != "GET" && !decodeJSON(w, r, &p) {
		return
	}
	b.mu.Lock() // only once the body is complete
	defer b.mu.Unlock()
	exists, on, other := s.jobState(id)
	if !exists {
		writeError(w, 404, "not_found", "tunnel not found")
		return
	}
	j := b.jobs[id]
	if r.Method != "GET" {
		if !p.Confirm {
			writeError(w, 422, "confirm", "confirm connection interruption")
			return
		}
		if r.Method == "PUT" {
			j.Hours = p.Hours
			j.Daily = p.Daily
			j.Zone = p.Zone
			if !j.valid() {
				writeError(w, 422, "schedule", "invalid restart schedule")
				return
			}
			j.Next = j.next(s.now())
			prev := b.jobs[id]
			b.jobs[id] = j
			if b.save() != nil {
				b.jobs[id] = prev
				writeError(w, 500, "schedule", "failed to save schedule")
				return
			}
			s.audit(r, a, "tunnel.schedule", id)
		} else {
			if !on || j.Retry > 0 || b.recovering() {
				writeError(w, 409, "stopped", "tunnel stopped or recovery in progress")
				return
			}
			s.cycle(id, s.now(), false)
			j = b.jobs[id]
			s.audit(r, a, "tunnel.restart", id)
		}
	}
	writeJSON(w, 200, map[string]any{"schedule": j, "enabled": on, "otherHealthy": other})
}
func (b *restartBook) recovering() bool {
	for jIndex := range b.jobs {
		j := b.jobs[jIndex]
		if j.Retry > 0 {
			return true
		}
	}
	return false
}
func (s *Server) cycle(id string, now time.Time, retry bool) {
	b := &s.restarts
	j := b.jobs[id]
	j.Last = now.UTC()
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	exists, on, _ := s.jobState(id)
	disabled := false
	tRows := s.cfg.Node.Config().Tunnels
	for tIndex := range tRows {
		t := &tRows[tIndex]
		if t.ID == id && t.Enabled != nil && !*t.Enabled {
			disabled = true
		}
	}
	switch {
	case !exists || disabled || (!on && !retry):
		j.Result = "skipped"
		j.Retry = 0
	case !retry && s.cfg.Node.StopTunnel(id) != nil:
		j.Result = "stop_failed"
	case s.cfg.Node.StartTunnel(id) != nil:
		// Start may fail after setting the runtime enabled bit. Reset it before retry.
		_ = s.cfg.Node.StopTunnel(id)
		j.Retry++
		j.RetryAt = now.Add(time.Second << min(j.Retry, 8)).UTC()
		j.Result = "retrying"
		s.log.Warn("tunnel restart failed", "tunnel", id, "attempt", j.Retry)
	default:
		// A schedule that passed during the retries is covered by this start.
		if retry && !j.Next.After(now) {
			j.Next = j.next(now)
		}
		j.Result = "started"
		j.Retry = 0
		j.RetryAt = time.Time{}
	}
	if j.Result == "started" {
		b.waiting = id
		b.waitUntil = now.Add(time.Minute)
	}
	if j.Result != "skipped" {
		s.AlertMonitor.Restart(id, j.Result != "started", now)
	}
	b.jobs[id] = j
	if b.save() != nil {
		s.log.Warn("restart state could not be saved")
	}
}

// maxRetryingTunnels is how many tunnels may wait for a retry before no
// further scheduled restart begins.
const maxRetryingTunnels = 2

func (s *Server) due(now time.Time) {
	b := &s.restarts
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.waiting != "" && now.Before(b.waitUntil) {
		tRows := s.cfg.Node.Tunnels()
		for tIndex := range tRows {
			t := &tRows[tIndex]
			if t.ID == b.waiting && t.Enabled && t.ReadyMembers == 0 {
				return
			}
		}
	}
	b.waiting = ""
	ids := make([]string, 0, len(b.jobs))
	for id := range b.jobs {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		x, y := b.jobs[ids[i]].Next, b.jobs[ids[j]].Next
		return x.Before(y) || x.Equal(y) && ids[i] < ids[j]
	})
	// Cycles never overlap, and retries that are due go first.
	retrying := 0
	for _, id := range ids {
		j := b.jobs[id]
		if j.Retry == 0 {
			continue
		}
		if !now.Before(j.RetryAt) {
			s.cycle(id, now, true)
			return
		}
		retrying++
	}
	// One tunnel that cannot start does not hold back the others. Two point at
	// a shared fault, under which every further cycle would lose a tunnel.
	if retrying >= maxRetryingTunnels {
		return
	}
	for _, id := range ids {
		j := b.jobs[id]
		if j.Retry > 0 || j.Next.IsZero() || j.Next.After(now) {
			continue
		}
		j.Next = j.next(now)
		b.jobs[id] = j
		s.cycle(id, now, false)
		_ = s.cfg.Store.AddAudit(context.Background(), store.AuditEntry{Admin: "schedule", Action: "tunnel.restart", Target: id})
		return
	}
}
func (s *Server) restartLoop(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.due(s.now())
		}
	}
}
