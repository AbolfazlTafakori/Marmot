package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"marmot/internal/store"
)

type sharedBook struct {
	previews map[sharedOwner]sharedChange
	rates    map[string][]time.Time
	noted    map[string]time.Time // last audit row per peer and refusal
	settle   time.Duration        // how long to ask for a lost commit answer; zero means sharedSettle
}

// sharedSettle, the 18 s of readiness checks and one last exchange stay
// below the 45 s after which either side reverts on its own.
const sharedSettle = 12 * time.Second

// sharedBodyLimit bounds a shared-tunnel message, from a peer or a page, and
// the other small operator requests read the same way.
const sharedBodyLimit = 8192

type sharedRequest struct {
	sharedMsg
	RemotePort uint16 `json:"remotePort,omitempty"`
}
type sharedMsg struct {
	Action string     `json:"action"`
	Spec   sharedSpec `json:"spec,omitempty"`
	Token  string     `json:"token,omitempty"`
}
type sharedResult struct {
	Code   string      `json:"code"`
	Before *sharedSpec `json:"before,omitempty"`
	After  *sharedSpec `json:"after,omitempty"`
}

func sharedDecode(raw []byte, v any) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return len(raw) <= sharedBodyLimit && d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}
func (b *sharedBook) permit(id string) bool {
	if b.rates == nil {
		b.rates = make(map[string][]time.Time)
	}
	now := time.Now()
	a := b.rates[id]
	for len(a) > 0 && now.Sub(a[0]) >= time.Minute {
		a = a[1:]
	}
	if len(a) >= 60 {
		return false
	}
	b.rates[id] = append(a, now)
	return true
}
func (s *Server) sharedIncoming(id, key string, raw []byte) []byte {
	var m sharedMsg
	r := sharedResult{Code: "invalid"}
	if sharedDecode(raw, &m) {
		r = s.sharedStep(sharedOwner{id, key, true}, m)
	}
	// An accepted probe is the peer reading its page, not an event.
	if m.Action == "probe" && r.Code == "allowed" || !s.sharedNoted(id, r.Code) {
		out, _ := json.Marshal(r)
		return out
	}
	stage := "invalid"
	switch m.Action {
	case "probe", "preview", "prepare", "check", "commit", "abort":
		stage = m.Action
	}
	_ = s.cfg.Store.AddAudit(context.Background(), store.AuditEntry{Admin: "peer/" + id, Target: id, Action: "shared." + stage + "." + r.Code})
	out, _ := json.Marshal(r)
	return out
}

// sharedNoted reports whether an answer to a peer belongs in the audit log.
// Any paired peer can send requests that are refused, as fast as it likes,
// so one row a minute stands for each kind of refusal.
func (s *Server) sharedNoted(id, code string) bool {
	switch code {
	case "invalid", "limited", "denied", "identity":
	default:
		return true
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.shared.noted == nil {
		s.shared.noted = map[string]time.Time{}
	}
	kind, now := id+"/"+code, time.Now()
	if last, ok := s.shared.noted[kind]; ok && now.Sub(last) < time.Minute {
		return false
	}
	s.shared.noted[kind] = now
	return true
}
func (s *Server) sharedRollback(b *sharedState) string {
	err := b.undo(s.cfg.ConfigPath, func(data []byte) error { _, _, err := s.applyFile(data, false); return err })
	if err != nil {
		isolate(s.cfg.ConfigPath+".shared", "shared")
		s.shared.previews = nil
		return "conflict"
	}
	return "reverted"
}
func (s *Server) sharedExpire(token string) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	b, e := sharedLoad(s.cfg.ConfigPath)
	if e == nil && b.Pending != nil && b.Pending.Token == token {
		id := b.Pending.Peer
		result := s.sharedRollback(&b)
		_ = s.cfg.Store.AddAudit(context.Background(), store.AuditEntry{Admin: "timer", Target: id, Action: "shared." + result})
	}
}
func (o sharedOwner) index() string {
	if o.Remote {
		return "in/" + o.Peer + "/" + o.Key
	}
	return "out/" + o.Peer + "/" + o.Key
}
func (s *Server) sharedStep(o sharedOwner, m sharedMsg) (reply sharedResult) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if o.Key == "" || sharedPeer(s.cfg.Node.Config(), o.Peer) != o.Key {
		return sharedCode("identity")
	}
	path := s.cfg.ConfigPath
	b, e := sharedLoad(path)
	if e != nil {
		return sharedCode("storage")
	}
	if needsReview(path + ".shared") {
		return sharedCode("conflict")
	}
	j := b.Pending
	finishing := j != nil && j.sharedOwner == o && j.Token == m.Token && (m.Action == "commit" || m.Action == "abort")
	if o.Remote && !finishing && !s.shared.permit(o.Peer) {
		return sharedCode("limited")
	}
	g := b.Grants[o.Peer]
	if o.Remote && (g.Key != o.Key || !g.Grant.Enabled) {
		return sharedCode("denied")
	}
	if m.Action == "probe" {
		return sharedCode("allowed")
	}
	if len(m.Token) != 32 {
		return sharedCode("invalid")
	}
	if b.Last[o.index()] == m.Token {
		return sharedCode("committed")
	}
	if s.shared.previews == nil {
		s.shared.previews = map[sharedOwner]sharedChange{}
	}
	if j != nil && (j.sharedOwner != o || j.Token != m.Token) {
		return sharedCode("busy")
	}
	if j != nil && (m.Action == "abort" || !time.Now().Before(j.Deadline)) {
		return sharedCode(s.sharedRollback(&b))
	}
	if s.accessGuard() != nil {
		return sharedCode("busy")
	}
	data, rev, e := s.readConfigFile()
	if e != nil {
		return sharedCode("storage")
	}
	switch m.Action {
	case "preview":
		return s.sharedPreview(&b, o, m, data, rev)
	case "prepare":
		return s.sharedPrepare(&b, o, m, data, rev)
	case "check", "commit":
		return s.sharedFinish(&b, o, m, data)
	case "abort":
		delete(s.shared.previews, o)
		return sharedCode("unchanged")
	}
	return sharedCode("invalid")
}

// sharedPreview checks a wanted change against the grant and the running
// configuration and remembers it. Nothing is applied.
func (s *Server) sharedPreview(b *sharedState, o sharedOwner, m sharedMsg, data []byte, rev string) sharedResult {
	j, grant := b.Pending, b.Grants[o.Peer].Grant
	p := m.Spec
	if p.Role == "" {
		p.Role = "entry"
		if o.Remote {
			p.Role = "exit"
		}
	}
	if p.Bind == "" {
		p.Bind = "127.0.0.1"
	}
	if j != nil || !p.valid() {
		return sharedCode("invalid")
	}
	if o.Remote && !grant.allows(p) {
		return sharedCode("denied")
	}
	prev, exists := b.Managed[p.ID]
	if p.Op == "create" && exists || p.Op != "create" && (!exists || prev.sharedOwner != o) {
		return sharedCode("scope")
	}
	if p.Op == "delete" && (prev.After.Role != "" && (p.Role != prev.After.Role || p.Bind != prev.After.Bind) || p.Port != prev.After.Port || p.Target != prev.After.Target || p.Protocol != prev.After.Protocol) {
		return sharedCode("scope")
	}
	doc, _ := readTree(data)
	next := sharedChange{sharedOwner: o, Token: m.Token, Revision: rev, After: p, Before: prev.After, Deadline: time.Now().Add(2 * time.Minute), Schema: doc["schema_version"] != nil}
	if _, err := next.render(data, false); err != nil {
		return sharedCode("conflict")
	}
	s.shared.previews[o] = next
	return sharedResult{"preview", &next.Before, &next.After}
}

// sharedPrepare applies the previewed change, journalled so that it reverts
// unless both sides commit it in time. The grant is checked again: it may
// have been narrowed since.
func (s *Server) sharedPrepare(b *sharedState, o sharedOwner, m sharedMsg, data []byte, rev string) sharedResult {
	j, grant := b.Pending, b.Grants[o.Peer].Grant
	if j != nil {
		return sharedCode("prepared")
	}
	next := s.shared.previews[o]
	if next.Token != m.Token || next.Revision != rev || time.Now().After(next.Deadline) {
		return sharedCode("stale")
	}
	if o.Remote && !grant.allows(next.After) {
		return sharedCode("denied")
	}
	out, err := next.render(data, false)
	if err != nil {
		return sharedCode("conflict")
	}
	next.Deadline = time.Now().Add(45 * time.Second)
	b.Pending = &next
	if b.save(s.cfg.ConfigPath) != nil {
		return sharedCode("storage")
	}
	delete(s.shared.previews, o)
	time.AfterFunc(time.Until(next.Deadline), func() { s.sharedExpire(next.Token) })
	if _, _, err = s.applyFile(out, false); err != nil {
		if s.sharedRollback(b) == "conflict" {
			return sharedCode("conflict")
		}
		return sharedCode("failed")
	}
	return sharedCode("prepared")
}

// sharedFinish answers a check of the applied change, or makes it final.
func (s *Server) sharedFinish(b *sharedState, o sharedOwner, m sharedMsg, data []byte) sharedResult {
	j := b.Pending
	if j == nil {
		return sharedCode("stale")
	}
	if _, err := j.render(data, true); err != nil {
		s.sharedRollback(b)
		return sharedCode("conflict")
	}
	doc, _ := readTree(data)
	var row map[string]any
	rows, _ := doc["tunnels"].([]map[string]any)
	for _, r := range rows {
		if r["id"] == j.After.ID {
			row = r
		}
	}
	if !sharedMatch(row, j.After.row(o)) || j.After.Op != "delete" && j.After.Role != "entry" && !sharedDestination(s.cfg.Node.Config(), j.After.Target) {
		return sharedCode("conflict")
	}
	if !s.sharedReady(j.After) {
		return sharedCode("waiting")
	}
	if m.Action == "check" {
		return sharedCode("ready")
	}
	if j.After.Op == "delete" {
		delete(b.Managed, j.After.ID)
	} else {
		b.Managed[j.After.ID] = *j
	}
	b.Pending = nil
	b.Last[o.index()] = m.Token
	if b.save(s.cfg.ConfigPath) != nil {
		return sharedCode("storage")
	}
	if !o.Remote {
		s.saveHistorySnapshot(data)
	}
	return sharedCode("committed")
}

// sharedReady reports whether the changed tunnel carries traffic, or is gone
// if that was the change.
func (s *Server) sharedReady(p sharedSpec) bool {
	ready := p.Op == "delete"
	tRows := s.cfg.Node.Tunnels()
	for tIndex := range tRows {
		t := &tRows[tIndex]
		if t.ID == p.ID {
			ready = p.Op != "delete" && t.ReadyMembers > 0 && t.Enabled
		}
	}
	return ready
}

func sharedCode(code string) sharedResult { return sharedResult{Code: code} }

func (g sharedGrant) validRole() bool {
	if g.Role == "entry" {
		return g.Low >= 1024 || g.Privileged
	}
	return (g.Role == "" || g.Role == "exit") && !g.Public && !g.Privileged
}
func (s *Server) sharedGrant(id, key string, change *sharedGrant) (sharedGrant, string) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	path := s.cfg.ConfigPath
	b, err := sharedLoad(path)
	if err != nil {
		return sharedGrant{}, "storage"
	}
	if change != nil {
		g := *change
		if g.Enabled && needsReview(path+".shared") {
			return sharedGrant{}, "conflict"
		}
		if g.Enabled && (key == "" || sharedPeer(s.cfg.Node.Config(), id) != key || !sharedID.MatchString(g.ID) || g.Low == 0 || g.High < g.Low || g.Target == 0 || !g.validRole() || g.Role != "entry" && !sharedDestination(s.cfg.Node.Config(), g.Target)) {
			return sharedGrant{}, "invalid"
		}
		delete(s.shared.previews, sharedOwner{id, key, true})
		if g.Enabled {
			b.Grants[id] = sharedConsent{key, g}
		} else {
			delete(b.Grants, id)
		}
		if b.save(path) != nil {
			return sharedGrant{}, "storage"
		}
		if j := b.Pending; j != nil && j.Remote && j.Peer == id && s.sharedRollback(&b) != "reverted" {
			return sharedGrant{}, "conflict"
		}
	}
	grant := b.Grants[id]
	if grant.Key != key {
		return sharedGrant{}, ""
	}
	return grant.Grant, ""
}

type sharedReport struct {
	Token  string       `json:"token,omitempty"`
	Local  sharedResult `json:"local"`
	Remote sharedResult `json:"remote"`
	Grant  *sharedGrant `json:"grant,omitempty"`
}

func (s *Server) sharedRemote(ctx context.Context, o sharedOwner, m sharedMsg) sharedResult {
	msg, _ := json.Marshal(m)
	raw, code := s.cfg.Node.SharedExchange(ctx, o.Peer, o.Key, msg)
	var r sharedResult
	if code != "" {
		return sharedResult{Code: code}
	}
	if sharedDecode(raw, &r) {
		switch r.Code {
		case "preview":
			if r.After != nil && *r.After == m.Spec && r.Before != nil && (*r.Before == sharedSpec{} || r.Before.valid() && r.Before.ID == m.Spec.ID) {
				return r
			}
		case "allowed", "limited", "identity", "storage", "denied", "invalid", "busy", "conflict", "scope", "stale", "prepared", "reverted", "unchanged", "failed", "waiting", "ready", "committed":
			return sharedResult{Code: r.Code}
		}
	}
	return sharedResult{Code: "unknown"}
}
func (s *Server) sharedRun(ctx context.Context, o sharedOwner, m sharedMsg, _ ...uint16) (sharedReport, int) {
	out := sharedReport{Token: m.Token, Remote: sharedResult{Code: "unchanged"}}
	if m.Action == "preview" {
		m.Token = randomToken(24)
		out.Token = m.Token
		out.Local = s.sharedStep(o, m)
		if out.Local.Code == "preview" {
			m.Spec = *out.Local.After
			if m.Spec.Role == "entry" {
				m.Spec.Role = "exit"
			} else {
				m.Spec.Role = "entry"
			}

			out.Remote = s.sharedRemote(ctx, o, m)
		}
		if out.Remote.Code != "preview" {
			return out, 409
		}
		return out, 200
	}
	m.Action = "prepare"
	out.Local = s.sharedStep(o, m)
	if out.Local.Code == "committed" {
		out.Remote.Code = "committed"
		return out, 200
	}
	if out.Local.Code != "prepared" {
		return out, 409
	}
	out.Remote = s.sharedRemote(ctx, o, m)
	m.Action = "check"
	deadline := time.Now().Add(18 * time.Second)
	if out.Remote.Code == "prepared" {
		for time.Now().Before(deadline) && ctx.Err() == nil {
			out.Local = s.sharedStep(o, m)
			if out.Local.Code != "waiting" && out.Local.Code != "ready" {
				break
			}
			out.Remote = s.sharedRemote(ctx, o, m)
			if out.Remote.Code != "waiting" && out.Remote.Code != "ready" {
				break
			}
			if out.Local.Code == "ready" && out.Remote.Code == "ready" {
				return s.sharedCommit(ctx, o, m, out)
			}
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}
	return s.sharedAbort(o, m, out)
}

// sharedCommit decides the change on both sides. The peer goes first; from
// then on the outcome must not depend on this browser staying connected. A
// commit without an answer may have been applied, and repeating it is safe.
func (s *Server) sharedCommit(ctx context.Context, o sharedOwner, m sharedMsg, out sharedReport) (sharedReport, int) {
	ctx = context.WithoutCancel(ctx)
	settle := s.shared.settle
	if settle <= 0 {
		settle = sharedSettle
	}
	m.Action = "commit"
	for until := time.Now().Add(settle); ; time.Sleep(500 * time.Millisecond) {
		out.Remote = s.sharedRemote(ctx, o, m)
		if c := out.Remote.Code; c != "unknown" && c != "offline" && c != "unsupported" || time.Now().After(until) {
			break
		}
	}
	if out.Remote.Code == "committed" {
		if out.Local = s.sharedStep(o, m); out.Local.Code == "committed" {
			return out, 200
		}
	}
	return s.sharedAbort(o, m, out)
}

// sharedAbort reverts both sides, unless the peer reports that the commit
// did reach it: then this side follows.
func (s *Server) sharedAbort(o sharedOwner, m sharedMsg, out sharedReport) (sharedReport, int) {
	m.Action = "abort"
	if out.Remote.Code != "committed" {
		result := s.sharedRemote(context.Background(), o, m)
		if result.Code != "unchanged" && result.Code != "denied" && result.Code != "busy" {
			out.Remote = result
		}
		if result.Code == "committed" {
			m.Action = "commit"
		}
	}
	if out.Local = s.sharedStep(o, m); out.Local.Code == "committed" && out.Remote.Code == "committed" {
		return out, 200
	}
	return out, 409
}
func (s *Server) sharedPanel(w http.ResponseWriter, r *http.Request, a *authCtx) {
	id := r.PathValue("peerId")
	key := sharedPeer(s.cfg.Node.Config(), id)
	o := sharedOwner{id, key, false}
	action := r.Method
	defer func() {
		if r.Method == "POST" || r.Method == "PUT" {
			s.audit(r, a, "shared."+action, id)
		}
	}()
	if key == "" {
		writeError(w, 404, "peer", "paired peer required")
		return
	}
	if r.Method == "POST" {
		var payload sharedRequest
		m := &payload.sharedMsg
		raw, ok := readBody(w, r, sharedBodyLimit)
		if !ok {
			return
		}
		valid := sharedDecode(raw, &payload) && (m.Action == "preview" && m.Token == "" && m.Spec.valid() || m.Action == "apply" && len(m.Token) == 32 && payload.RemotePort == 0 && m.Spec == (sharedSpec{}))
		if !valid {
			writeError(w, 422, "invalid", "invalid shared operation")
			return
		}
		out, status := s.sharedRun(r.Context(), o, *m, payload.RemotePort)
		action = m.Action + "." + out.Local.Code + "." + out.Remote.Code
		writeJSON(w, status, out)
		return
	}
	var grant *sharedGrant
	if r.Method == "PUT" {
		grant = &sharedGrant{}
		raw, ok := readBody(w, r, sharedBodyLimit)
		if !ok {
			return
		}
		if !sharedDecode(raw, grant) {
			writeError(w, 422, "invalid", "invalid grant")
			return
		}
	}
	current, code := s.sharedGrant(id, key, grant)
	if code != "" {
		writeError(w, 409, code, "check grant and pending operation")
		return
	}
	out := sharedReport{Grant: &current, Local: sharedResult{Code: "allowed"}}
	if r.Method == "GET" {
		out.Remote = s.sharedRemote(r.Context(), o, sharedMsg{Action: "probe"})
	}
	writeJSON(w, 200, out)
}
