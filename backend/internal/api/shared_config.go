package api

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"marmot/internal/config"
)

// The only writable object is a canonical single-member, single-port relay.
type sharedSpec struct {
	Role     string `json:"role,omitempty"`
	Bind     string `json:"bind,omitempty"`
	Op       string `json:"op"`
	ID       string `json:"id"`
	Port     uint16 `json:"port"`
	Target   uint16 `json:"target"`
	Protocol string `json:"protocol"`
}
type sharedGrant struct {
	Role       string `json:"role,omitempty"`
	Public     bool   `json:"public,omitempty"`
	Privileged bool   `json:"privileged,omitempty"`
	Enabled    bool   `json:"enabled"`
	ID         string `json:"id"`
	Low        uint16 `json:"low"`
	High       uint16 `json:"high"`
	Target     uint16 `json:"target"`
}
type sharedOwner struct {
	Peer, Key string
	Remote    bool
}
type sharedChange struct {
	sharedOwner
	Token, Revision string
	Deadline        time.Time
	Before, After   sharedSpec
	Schema          bool
}
type sharedConsent struct {
	Key   string
	Grant sharedGrant
}
type sharedState struct {
	Grants  map[string]sharedConsent
	Managed map[string]sharedChange
	Pending *sharedChange
	Last    map[string]string
}

func sharedLoad(path string) (sharedState, error) {
	s := sharedState{Grants: map[string]sharedConsent{}, Managed: map[string]sharedChange{}, Last: map[string]string{}}
	raw, e := os.ReadFile(path + ".shared")
	if errors.Is(e, os.ErrNotExist) {
		return s, nil
	}
	if e == nil {
		var disk sharedState
		e = json.Unmarshal(raw, &disk)
		if e == nil && (disk.Grants == nil || disk.Managed == nil || disk.Last == nil) {
			e = errSharedConflict
		}
		if j := disk.Pending; j != nil && (j.Key == "" || j.Peer == "" || len(j.Token) != 32 || !j.After.valid() || j.Deadline.IsZero() || j.Before.ID != "" && (j.After.ID != j.Before.ID || !j.Before.valid())) {
			e = errSharedConflict
		}
		if e == nil {
			s = disk
		}
	}
	return s, e
}
func (b *sharedState) save(path string) error {
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return writeFileAtomic(path+".shared", raw)
}

var sharedID = regexp.MustCompile("^[a-z][a-z0-9-]{0,47}$")

func (p sharedSpec) valid() bool {
	return sharedID.MatchString(p.ID) && (p.Op == "create" || p.Op == "edit" || p.Op == "delete") && p.Port != 0 && p.Target != 0 && (p.Role == "" || p.Role == "entry" || p.Role == "exit") && (p.Bind == "" || p.Bind == "127.0.0.1" || p.Bind == "0.0.0.0") && (p.Protocol == "tcp" || p.Protocol == "udp" || p.Protocol == "tcp+udp")
}
func (g sharedGrant) allows(p sharedSpec) bool {
	if p.Role == "entry" {
		if g.Role != "entry" || p.Port < 1024 && !g.Privileged || p.Bind == "0.0.0.0" && !g.Public {
			return false
		}
	} else if g.Role == "entry" {
		return false
	}
	return g.Enabled && g.ID == p.ID && p.Port >= g.Low && p.Port <= g.High && p.Target == g.Target
}
func sharedPeer(c *config.Config, peer string) string {
	for pIndex := range c.Peers {
		p := &c.Peers[pIndex]
		if p.ID == peer && !config.IsPendingPublicKey(p.PublicKey) {
			return p.PublicKey
		}
	}
	return ""
}
func (p sharedSpec) row(o sharedOwner) map[string]any {
	if p.ID == "" || p.Op == "delete" {
		return nil
	}
	role := "exit"
	bind := "127.0.0.1"
	if p.Role == "exit" || p.Role == "" && o.Remote {
		role = "entry"
	} else if p.Role == "entry" {
		bind = p.Bind
	}
	service := map[string]any{"id": "shared", "kind": "port", "class": "tunneled", "bind": bind, "port": int(p.Port), "target_port": int(p.Target), "protocols": strings.Split(p.Protocol, "+")}
	if p.Role != "" {
		service["allowed_targets"] = []string{config.RelayTarget(p.Role, p.Target)}
	}
	return map[string]any{"id": p.ID, "name": p.ID, "profile": "stable", "mode": "relay", "enabled": true,
		"members":  []map[string]any{{"peer_id": o.Peer, "role": role, "weight": 1}},
		"services": []map[string]any{service}}
}
func sharedMatch(row, want map[string]any) bool {
	if want == nil {
		return row == nil
	}
	raw, err := encodeTree(want)
	if err != nil {
		return false
	}
	canonical, err := readTree(raw)
	return err == nil && reflect.DeepEqual(row, canonical)
}
func sharedDestination(c *config.Config, port uint16) bool {
	if h := c.PanelIntegration.TargetHost; h != "" && h != "127.0.0.1" {
		return false
	}
	for k := range c.PanelIntegration.Targets {
		if n, e := strconv.ParseUint(k, 10, 16); e == nil && n == uint64(port) {
			return false
		}
	}
	return collision(c, -1, int(port), int(port)) == nil
}

var errSharedConflict = errors.New("shared tunnel changed")

func (j sharedChange) render(data []byte, undo bool) ([]byte, error) {
	doc, e := readTree(data)
	if e != nil {
		return nil, e
	}
	loaded, e := config.Parse(data)
	if e != nil {
		return nil, e
	}
	c := loaded.Config
	rows, _ := doc["tunnels"].([]map[string]any)
	if len(rows) != len(c.Tunnels) {
		return nil, errSharedConflict
	}
	var current map[string]any
	idx := -1
	for i, r := range rows {
		if r["id"] == j.After.ID {
			current = r
			idx = i
			break
		}
	}
	from, to := j.Before, j.After
	if undo {
		from, to = to, from
	}
	if !sharedMatch(current, from.row(j.sharedOwner)) {
		if undo && sharedMatch(current, to.row(j.sharedOwner)) {
			return data, nil
		}
		return nil, errSharedConflict
	}
	if sharedPeer(c, j.Peer) != j.Key {
		if !undo {
			return nil, errSharedConflict
		}
		// Never recreate membership after a peer removal or rekey.
		to = sharedSpec{}
	}
	if idx >= 0 {
		c.Tunnels = append(c.Tunnels[:idx], c.Tunnels[idx+1:]...)
	}
	if newRow := to.row(j.sharedOwner); newRow != nil {
		if to.Role != "exit" && collision(c, -1, int(to.Port), int(to.Port)) != nil || to.Role != "entry" && !sharedDestination(c, to.Target) {
			return nil, errSharedConflict
		}
		if idx >= 0 {
			rows[idx] = newRow
		} else {
			rows = append(rows, newRow)
		}
		doc["schema_version"] = 2
	} else if idx >= 0 {
		rows = append(rows[:idx], rows[idx+1:]...)
	}
	if len(rows) > 0 {
		doc["tunnels"] = rows
	} else {
		delete(doc, "tunnels")
		if undo && !j.Schema {
			delete(doc, "schema_version")
		}
	}
	out, e := encodeTree(doc)
	if e != nil {
		return nil, e
	}
	_, e = config.Parse(out)
	return out, e
}
func (b *sharedState) undo(path string, apply func([]byte) error) error {
	j := b.Pending
	if j == nil {
		return nil
	}
	data, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	out, e := j.render(data, true)
	if e != nil {
		return e
	}
	if !reflect.DeepEqual(data, out) {
		if e := apply(out); e != nil {
			return e
		}
	}
	b.Pending = nil
	return b.save(path)
}
func recoverShared(path string) (bool, error) {
	b, e := sharedLoad(path)
	if e != nil || b.Pending == nil {
		return false, e
	}
	return true, b.undo(path, func(data []byte) error { return writeFileAtomic(path, data) })
}
