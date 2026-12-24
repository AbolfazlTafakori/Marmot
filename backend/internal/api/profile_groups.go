package api

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"marmot/internal/serviceprofile"
)

// Administrative configuration, never returned to the browser.
type profileTarget struct {
	URL   string `json:"url"`
	Unit  string `json:"unit"`
	Token string `json:"token"`
}
type profileGroups struct {
	Targets map[string][2]profileTarget `json:"targets"`
	Grants  map[string]string           `json:"grants"`
	client  *http.Client
	busy    atomic.Bool
}

var groupName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,47}$")
var tokenFormat = regexp.MustCompile("^[A-Za-z0-9_-]{43,128}$")

func linkUnit(name string) bool {
	return allowedUnit.MatchString(name) && serviceprofile.Owner(name) != serviceprofile.Carrier
}

func (u *unitRegistry) loadGroups() error {
	path := os.Getenv("MARMOT_PROFILE_GROUPS")
	if path == "" {
		return nil
	}
	f, err := os.Open(path) //nolint:gosec // Configuration path from the service administrator only.
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	g := &u.groups
	d := json.NewDecoder(io.LimitReader(f, 1<<20))
	d.DisallowUnknownFields()
	bad := errors.New("invalid profile group configuration")
	if d.Decode(g) != nil || d.Decode(new(any)) != io.EOF || len(g.Targets) > 64 {
		return bad
	}
	used := map[string]bool{}
	for name, token := range g.Grants {
		if !linkUnit(name) || !slices.Contains(u.names, name) || !tokenFormat.MatchString(token) || used[token] || u.dir == "" {
			return bad
		}
		used[token] = true
	}
	ids := map[string]bool{}
	for group, pair := range g.Targets {
		if !groupName.MatchString(group) || pair[0].URL == pair[1].URL {
			return bad
		}
		for _, t := range pair {
			a, err := url.Parse(t.URL)
			id := t.URL + "/" + t.Unit
			if err != nil || a.Scheme != "https" || a.Hostname() == "" || a.User != nil || a.RawQuery != "" || a.Fragment != "" || a.ForceQuery || strings.HasSuffix(t.URL, "/") || !linkUnit(t.Unit) || !tokenFormat.MatchString(t.Token) || ids[id] || used[t.Token] {
				return bad
			}
			ids[id] = true
			used[t.Token] = true
		}
	}
	g.client = &http.Client{Timeout: 6 * time.Second, Transport: &http.Transport{MaxResponseHeaderBytes: 16384, IdleConnTimeout: 30 * time.Second}}
	return nil
}

// A grant can change only its named existing non-secret link profile over TLS.
func (s *Server) delegatedProfile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	token := s.units.groups.Grants[name]
	if r.TLS == nil || !linkUnit(name) || token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2*serviceprofile.Limit))
		var v profileView
		if err != nil || json.Unmarshal(data, &v) != nil || v.Revision == "" {
			writeError(w, 400, "profile_required", "existing profile required")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
	}
	s.unitProfile(w, r, nil)
}

func (g *profileGroups) remote(ctx context.Context, t profileTarget, method string, v profileView) (profileView, error) {
	var result profileView
	data, err := json.Marshal(v)
	if err != nil {
		return result, err
	}
	var body io.Reader
	if method != http.MethodGet {
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, t.URL+"/api/v1/system/delegated/"+url.PathEscape(t.Unit), body)
	if err != nil {
		return result, err
	}
	req.Header.Set("Authorization", "Bearer "+t.Token)
	req.Header.Set("Content-Type", "application/json")
	c := *g.client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		return result, errors.New("unreachable")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		return result, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	d := json.NewDecoder(io.LimitReader(resp.Body, 2*serviceprofile.Limit))
	d.DisallowUnknownFields()
	if d.Decode(&result) != nil || d.Decode(new(any)) != io.EOF || result.Revision == "" || result.Profile.Validate(t.Unit) != nil {
		return profileView{}, errors.New("invalid or absent profile")
	}
	if method != http.MethodGet && (result.Profile != v.Profile || method == http.MethodPost && v.Revision != result.Revision) {
		return profileView{}, errors.New("unexpected remote response")
	}
	return result, nil
}

type groupItem struct {
	Group string      `json:"group"`
	Side  int         `json:"side"`
	Unit  string      `json:"unit"`
	Value profileView `json:"value"`
}
type groupRequest struct {
	Action string      `json:"action"`
	Groups []string    `json:"groups"`
	Items  []groupItem `json:"items,omitempty"`
}

func paired(a, b serviceprofile.Profile) bool {
	if strings.HasPrefix(a.Mode, "shabdiz-") {
		return a.Role == "server" && b.Role == "client" && a.Mode == b.Mode
	}
	if a.Source != "" && b.Source != "" && (a.Source != b.Addr || b.Source != a.Addr || a.GREKey != b.GREKey || a.KernelPort != b.KernelPort) {
		return false
	}
	return a.Role == "server" && b.Role == "client" && a.Mode == b.Mode && a.MTU == b.MTU && a.PSK == b.PSK && a.TLSCrypt == b.TLSCrypt && a.Local == b.Peer && a.Peer == b.Local && a.Near == b.Far && a.Far == b.Near
}

func (s *Server) groupProfiles(w http.ResponseWriter, r *http.Request, a *authCtx) {
	w.Header().Set("Cache-Control", "no-store")
	g := &s.units.groups
	if r.Method == http.MethodGet {
		names := []string{}
		for name := range g.Targets {
			names = append(names, name)
		}
		slices.Sort(names)
		writeJSON(w, 200, names)
		return
	}
	var q groupRequest
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF || len(q.Groups) < 1 || len(q.Groups) > 16 || !slices.Contains([]string{"load", "preview", "apply"}, q.Action) || q.Action != "load" && len(q.Items) != 2*len(q.Groups) {
		writeError(w, 400, "bad_group", "invalid batch")
		return
	}
	if !g.busy.CompareAndSwap(false, true) {
		writeError(w, 409, "busy", "another group operation is running")
		return
	}
	defer g.busy.Store(false)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	result, err := g.coordinate(ctx, q)
	if q.Action == "apply" {
		action := "profiles.applied"
		if err != nil {
			action = "profiles.failed"
		}
		for _, name := range q.Groups {
			if groupName.MatchString(name) {
				s.audit(r, a, action, name)
			}
		}
	}
	if err != nil {
		writeError(w, 409, "group_failed", err.Error())
		return
	}
	writeJSON(w, 200, result)
}

func (g *profileGroups) coordinate(ctx context.Context, q groupRequest) ([]groupItem, error) {
	seen := map[string]bool{}
	var targets []profileTarget
	var before, after []groupItem
	for _, name := range q.Groups {
		pair, ok := g.Targets[name]
		if !ok || seen[name] {
			return nil, errors.New("unknown or duplicate group")
		}
		seen[name] = true
		for side, t := range pair {
			v, err := g.remote(ctx, t, http.MethodGet, profileView{})
			if err != nil {
				return nil, fmt.Errorf("%s/%d: %w", name, side, err)
			}
			item := groupItem{name, side, t.Unit, v}
			before = append(before, item)
			if q.Action != "load" {
				proposed := q.Items[len(targets)]
				if proposed.Group != name || proposed.Side != side || proposed.Unit != t.Unit || proposed.Value.Revision != v.Revision {
					return nil, fmt.Errorf("%s/%d: reload changed profile", name, side)
				}
				if err := proposed.Value.Profile.Validate(t.Unit); err != nil {
					return nil, fmt.Errorf("%s/%d: %w", name, side, err)
				}
				for j := range after {
					if targets[j].URL == t.URL && conflictingProfiles(after[j].Value.Profile, proposed.Value.Profile) {
						return nil, fmt.Errorf("%s/%d: conflicting interface, address or listener", name, side)
					}
				}
				if _, err := g.remote(ctx, t, http.MethodPost, proposed.Value); err != nil {
					return nil, fmt.Errorf("%s/%d: %w", name, side, err)
				}
				item = proposed
			}
			targets = append(targets, t)
			after = append(after, item)
		}
		if q.Action != "load" && !paired(after[len(after)-2].Value.Profile, after[len(after)-1].Value.Profile) {
			return nil, fmt.Errorf("%s: check roles, mode, MTU, TLS Crypt, addresses and subnets", name)
		}
	}
	if q.Action != "apply" {
		return after, nil
	}
	var saved []int
	rollback := func(index int, cause error) error {
		recovery, stop := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer stop()
		uncertain := []string{fmt.Sprintf("%s/%d", after[index].Group, after[index].Side)}
		for i := len(saved) - 1; i >= 0; i-- {
			j := saved[i]
			old := before[j].Value
			old.Revision = after[j].Value.Revision
			if _, err := g.remote(recovery, targets[j], http.MethodPut, old); err != nil {
				uncertain = append(uncertain, fmt.Sprintf("%s/%d", after[j].Group, after[j].Side))
			}
		}
		return fmt.Errorf("save unconfirmed, check %s: %w", strings.Join(uncertain, ", "), cause)
	}
	for i, t := range targets {
		if after[i].Value == before[i].Value {
			continue
		}
		v, err := g.remote(ctx, t, http.MethodPut, after[i].Value)
		if err != nil {
			return nil, rollback(i, err)
		}
		after[i].Value = v
		saved = append(saved, i)
	}
	for i, t := range targets {
		v, err := g.remote(ctx, t, http.MethodGet, profileView{})
		if err != nil || v != after[i].Value {
			return nil, rollback(i, errors.New("verification failed"))
		}
	}
	return after, nil
}

func conflictingProfiles(a, b serviceprofile.Profile) bool {
	if a.Device != "" && b.Device != "" && (a.Device == b.Device || netip.MustParseAddr(a.Local) == netip.MustParseAddr(b.Local)) {
		return true
	}
	if a.Role == "server" && b.Role == "server" && strings.HasPrefix(a.Mode, "shabdiz-") && strings.HasPrefix(b.Mode, "shabdiz-") && a.Peer == b.Peer {
		return true
	}
	if a.KernelPort != 0 && a.KernelPort == b.KernelPort {
		return true
	}
	udp := func(m string) bool {
		return m == "shabdiz-udp" || m == "awg" || m == "wireguard" || m == "openvpn-udp" || m == "direct-masque"
	}
	x, ex := netip.ParseAddrPort(a.Addr)
	y, ey := netip.ParseAddrPort(b.Addr)
	if ex != nil && ey != nil {
		return a.Source == b.Source && a.Addr == b.Addr && a.Mode == b.Mode && a.GREKey == b.GREKey
	}
	if ex != nil {
		return b.Role == "server" && a.KernelPort != 0 && udp(b.Mode) && int(y.Port()) == a.KernelPort
	}
	if ey != nil {
		return a.Role == "server" && b.KernelPort != 0 && udp(a.Mode) && int(x.Port()) == b.KernelPort
	}
	if a.Role != "server" || b.Role != "server" {
		return false
	}
	return udp(a.Mode) == udp(b.Mode) && x.Port() == y.Port() && (x.Addr() == y.Addr() || x.Addr().IsUnspecified() || y.Addr().IsUnspecified())
}
