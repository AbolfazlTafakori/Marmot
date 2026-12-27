package alerts

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"marmot/internal/config"
	"marmot/internal/node"
	"marmot/internal/telemetry"
)

// Threshold defines a sustained percentage threshold.
type Threshold struct {
	Enabled bool `json:"enabled"`
	Percent int  `json:"percent"`
	Seconds int  `json:"seconds"`
}

// Rules selects which transitions should be reported.
type Rules struct {
	Quota        bool      `json:"quota"`
	Certificates bool      `json:"certificates"`
	Failover     bool      `json:"failover"`
	Restart      bool      `json:"restart"`
	CPU          Threshold `json:"cpu"`
	RAM          Threshold `json:"ram"`
	Disk         Threshold `json:"disk"`
	Loss         Threshold `json:"loss"`
}

// Values contains the latest available resource and loss measurements.
type Values struct {
	CPU  *float64 `json:"cpu"`
	RAM  *float64 `json:"ram"`
	Disk *float64 `json:"disk"`
	Loss *float64 `json:"loss"`
}
type incident struct {
	Since  time.Time
	Active bool
	Tag    string
}
type saved struct {
	Rules   Rules
	State   map[string]incident
	Pending []Notice
}

// Monitor tracks incidents and notifications across restarts.
type Monitor struct {
	mu     sync.Mutex
	file   string
	self   string
	data   saved
	values Values
	Sample func() Values
	node   *node.Node
}

// ValidSnapshot checks the complete persisted monitor state before startup.
func ValidSnapshot(raw []byte) bool {
	var data saved
	if json.Unmarshal(raw, &data) != nil || data.State == nil {
		return false
	}
	for _, t := range []Threshold{data.Rules.CPU, data.Rules.RAM, data.Rules.Disk, data.Rules.Loss} {
		if t.Enabled && (t.Percent < 1 || t.Percent > 100 || t.Seconds < 1 || t.Seconds > 86400) {
			return false
		}
	}
	return true
}

// NewMonitor loads the local notification state for a node.
func NewMonitor(dir, self string, n *node.Node, sample func() Values) *Monitor {
	m := &Monitor{file: filepath.Join(dir, "panel-alerts.json"), self: self, Sample: sample, node: n}
	if b, err := os.ReadFile(m.file); err == nil {
		var state saved
		if json.Unmarshal(b, &state) == nil {
			m.data = state
		}
	}
	if m.data.State == nil {
		m.data.State = map[string]incident{}
	}
	return m
}
func (m *Monitor) Read() (Rules, Values) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.data.Rules, m.values
}

// Set replaces the rules and retains matching active incidents.
func (m *Monitor) Set(r Rules) error {
	for _, t := range []Threshold{r.CPU, r.RAM, r.Disk, r.Loss} {
		if t.Enabled && (t.Percent < 1 || t.Percent > 100 || t.Seconds < 1 || t.Seconds > 86400) {
			return fmt.Errorf("invalid threshold")
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	prev := m.data
	m.data.Rules = r
	retained := map[string]incident{}
	for k, v := range prev.State {
		if r.enabled(k) {
			retained[k] = v
		}
	}
	m.data.State = retained
	m.data.Pending = nil
	for _, n := range prev.Pending {
		if r.enabled(n.Kind) {
			m.data.Pending = append(m.data.Pending, n)
		}
	}
	if err := m.persist(); err != nil {
		m.data = prev
		return err
	}
	return nil
}
func (r Rules) enabled(key string) bool {
	k, _, _ := strings.Cut(key, ".")
	switch k {
	case "quota":
		return r.Quota
	case "certificate":
		return r.Certificates
	case "failover":
		return r.Failover
	case "restart":
		return r.Restart
	case "cpu":
		return r.CPU.Enabled
	case "ram":
		return r.RAM.Enabled
	case "disk":
		return r.Disk.Enabled
	case "loss":
		return r.Loss.Enabled
	}
	return false
}
func (m *Monitor) persist() error {
	b, e := json.Marshal(m.data)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(m.file), ".notices-")
	if e != nil {
		return e
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), m.file)
}
func importance(k string) int {
	if strings.HasPrefix(k, "restart.") || strings.Contains(k, "expired") || strings.HasPrefix(k, "quota.100") || strings.HasPrefix(k, "peer.") || strings.HasPrefix(k, "failover.") {
		return 3
	}
	if strings.HasPrefix(k, "certificate.") {
		return 2
	}
	return 1
}
func enqueue(q []Notice, n Notice) []Notice {
	if len(q) >= maxQueued {
		at := -1
		score := importance(n.Kind)
		for i, x := range q {
			if importance(x.Kind) < score {
				score = importance(x.Kind)
				at = i
			}
		}
		if at < 0 {
			return q
		}
		q = append(q[:at], q[at+1:]...)
	}
	return append(q, n)
}

type noticeDetail struct{ fa, en string }

func (m *Monitor) send(k, id string, now time.Time, ok bool, detail ...noticeDetail) {
	safe := new(telemetry.LogHub)
	self := safe.Scrub(m.self)
	id = safe.Scrub(id)
	fa, en := "هشدار", "Alert"
	if ok {
		fa, en = "رفع شد", "Recovered"
	}
	var body noticeDetail
	switch {
	case len(detail) > 0:
		body = detail[0]
	case strings.HasPrefix(k, "failover."):
		body = noticeDetail{"بازگشت تونل " + id + " به خروجی اصلی", "Tunnel " + id + " returned to the primary exit"}
	default:
		body = noticeDetail{"راه\u200cاندازی دوبارهٔ تونل " + id, "Tunnel restart for " + id}
	}
	text := fmt.Sprintf("%s · %s · %s\n%s · %s · %s", fa, self, safe.Scrub(body.fa), en, self, safe.Scrub(body.en))
	if ok {
		k += ".recovered"
	}
	m.data.Pending = enqueue(m.data.Pending, Notice{Node: self, At: now, Text: text, Kind: k})
}
func (m *Monitor) transition(kind, id, tag string, now time.Time, raise, clear bool, delay time.Duration, detail ...noticeDetail) {
	key := kind + "." + id
	p := m.data.State[key]
	if p.Active && (clear || tag != p.Tag) {
		m.send(kind, id, now, true, detail...)
		p = incident{}
	}
	if raise && !p.Active {
		if p.Since.IsZero() {
			p.Since = now
		}
		if now.Sub(p.Since) >= delay {
			p.Active = true
			p.Tag = tag
			m.send(kind, id, now, false, detail...)
		}
	} else if !raise && !p.Active {
		p.Since = time.Time{}
	}
	if p.Since.IsZero() {
		delete(m.data.State, key)
	} else {
		m.data.State[key] = p
	}
}

// Restart records a scheduled tunnel restart outcome.
func (m *Monitor) Restart(id string, failed bool, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.data.Rules.Restart {
		return
	}
	m.transition("restart.failed", id, "", now, failed, !failed, 0)
	_ = m.persist()
}

// Switch records a failover event.
func (m *Monitor) Switch(e node.Event) {
	if e.Type != node.EventFailover {
		return
	}
	id, ok := e.Data["tunnel"].(string)
	if !ok || id == "" || e.Data["to"] == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.data.Rules.Failover {
		return
	}
	key := "failover.backup." + id
	old := m.data.State[key]
	dest := fmt.Sprint(e.Data["to"])
	if !old.Active || old.Tag != dest {
		from := fmt.Sprint(e.Data["from"])
		if from == "<nil>" {
			from = "—"
		}
		m.send("failover.backup", id, e.At, false, noticeDetail{fmt.Sprintf("تونل %s از %s به %s منتقل شد", id, from, dest), fmt.Sprintf("Tunnel %s switched from %s to %s", id, from, dest)})
		m.data.State[key] = incident{e.At, true, dest}
		_ = m.persist()
	}
}
func (m *Monitor) quota(id string, used, max uint64, now time.Time) {
	for _, pct := range []uint64{80, 100} {
		high := max > 0 && float64(used)*100 >= float64(max)*float64(pct)
		kind := fmt.Sprintf("quota.%d", pct)
		if pct == 80 && max > 0 && used >= max && !m.data.State[kind+"."+id].Active {
			continue
		}
		m.transition(kind, id, "", now, high, !high, 0, noticeDetail{fmt.Sprintf("سهمیهٔ %s، مصرف %d از %d بایت، آستانه %d٪", id, used, max, pct), fmt.Sprintf("%s used %d of %d bytes, quota threshold %d%%", id, used, max, pct)})
	}
}
func (m *Monitor) cert(id, file string, now time.Time) {
	b, e := os.ReadFile(file)
	if e != nil {
		return
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return
	}
	c, e := x509.ParseCertificate(block.Bytes)
	if e != nil {
		return
	}
	tag := c.SerialNumber.String() + "-" + c.NotAfter.UTC().String()
	for _, d := range []int{14, 3, 0} {
		k := fmt.Sprintf("certificate.%dd", d)
		if d == 0 {
			k = "certificate.expired"
		}
		warn := c.NotAfter.Sub(now) <= time.Duration(d)*24*time.Hour
		remaining := c.NotAfter.Sub(now)
		if (d == 14 && remaining <= 72*time.Hour || d == 3 && remaining <= 0) && !m.data.State[k+"."+id].Active {
			continue
		}
		name := id
		if len(c.DNSNames) > 0 {
			name += " " + c.DNSNames[0]
		}
		when := c.NotAfter.UTC().Format("2006-01-02 15:04 UTC")
		m.transition(k, id, tag, now, warn, !warn, 0, noticeDetail{fmt.Sprintf("گواهی %s، زمان انقضا %s", name, when), fmt.Sprintf("Certificate for %s expires on %s", name, when)})
	}
}
func (m *Monitor) sample(c *config.Config, st node.Status, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.data.Rules
	if r == (Rules{}) {
		return
	}
	before := make(map[string]incident, len(m.data.State))
	for k, v := range m.data.State {
		before[k] = v
	}
	values := Values{}
	if m.Sample != nil {
		values = m.Sample()
	}
	for _, p := range st.Peers {
		if r.Quota {
			m.quota("peer "+string(p.ID), p.QuotaUsed, p.QuotaBytes, now)
		}
		for ssIndex := range p.Sessions {
			ss := &p.Sessions[ssIndex]
			for pathIndex := range ss.Paths {
				path := &ss.Paths[pathIndex]
				if path.Scored {
					v := path.Loss * 100
					if values.Loss == nil || *values.Loss < v {
						values.Loss = &v
					}
				}
			}
		}
	}
	if m.node != nil {
		tRows := m.node.Tunnels()
		for tIndex := range tRows {
			t := &tRows[tIndex]
			if r.Quota {
				m.quota("tunnel "+t.ID, t.BytesUsed, t.QuotaBytes, now)
			}
			if active := m.data.State["failover.backup."+t.ID]; r.Failover && active.Active && now.Sub(active.Since) > time.Second && m.node.PrimaryReady(*t, now) {
				m.transition("failover.backup", t.ID, active.Tag, now, false, true, 0)
			}
			if r.Restart && t.Enabled && t.ReadyMembers > 0 {
				m.transition("restart.failed", t.ID, "", now, false, true, 0)
			}
		}
	}
	m.values = values
	for _, p := range []struct {
		k    string
		rule Threshold
		v    *float64
	}{{"cpu", r.CPU, values.CPU}, {"ram", r.RAM, values.RAM}, {"disk", r.Disk, values.Disk}, {"loss", r.Loss, values.Loss}} {
		if !p.rule.Enabled {
			continue
		}
		if p.v == nil {
			if !m.data.State[p.k+".high.local"].Active {
				delete(m.data.State, p.k+".high.local")
			}
			continue
		}
		limit := float64(p.rule.Percent)
		fa := map[string]string{"cpu": "پردازنده", "ram": "حافظه", "disk": "دیسک", "loss": "افت بسته"}[p.k]
		en := map[string]string{"cpu": "CPU usage", "ram": "Memory usage", "disk": "Disk usage", "loss": "Packet loss"}[p.k]
		m.transition(p.k+".high", "local", "", now, *p.v >= limit, *p.v <= max(0, limit-min(3, limit/2)), time.Duration(p.rule.Seconds)*time.Second, noticeDetail{
			fmt.Sprintf("%s %.1f٪ (آستانه %d٪، %d ثانیه)", fa, *p.v, p.rule.Percent, p.rule.Seconds),
			fmt.Sprintf("%s is %.1f%% (threshold %d%% for %d seconds)", en, *p.v, p.rule.Percent, p.rule.Seconds)})
	}
	if r.Certificates {
		if c.API.TLSCert != "" {
			m.cert("panel", c.API.TLSCert, now)
		}
		for _, l := range c.TransportListen {
			if f, _ := l.Options["cert_file"].(string); f != "" {
				m.cert(fmt.Sprintf("%s %d", l.Transport, l.Port), f, now)
			}
		}
	}
	if !reflect.DeepEqual(before, m.data.State) {
		_ = m.persist()
	}
}
func (m *Monitor) front() (Notice, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.data.Pending) == 0 {
		return Notice{}, false
	}
	return m.data.Pending[0], true
}
func (m *Monitor) ack(n Notice) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.data.Pending) > 0 && m.data.Pending[0] == n {
		m.data.Pending = m.data.Pending[1:]
		_ = m.persist()
	}
}

// Renewal records a certificate renewal outcome.
func (m *Monitor) Renewal(name string, failed bool, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.data.Rules.Certificates {
		return
	}
	m.transition("certificate.renewal", name, "", now, failed, !failed, 0, noticeDetail{"تمدید گواهی " + name, "Certificate renewal for " + name})
	_ = m.persist()
}
