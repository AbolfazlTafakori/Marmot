package generation

import (
	"encoding/binary"
	"io"
	"reflect"
	"slices"
	"sort"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/node"
	"marmot/internal/steering"
)

// Each generation owns its own sorted service indices. Adding a service
// can renumber every existing selector on that worker's private socket.
type serviceKey struct {
	tunnel  core.NodeID
	service string
}
type socketKey struct {
	tunnel core.NodeID
	bind   string
	port   uint16
	proto  core.Proto
}
type routeTable struct {
	roles    map[core.NodeID]map[core.NodeID]string
	keys     []serviceKey
	rules    []steering.Rule
	bySocket map[socketKey]int
	entry    bool
}

func compileRoutes(c *config.Config) (*routeTable, error) {
	t := &routeTable{bySocket: make(map[socketKey]int), roles: make(map[core.NodeID]map[core.NodeID]string)}
	byID := make(map[serviceKey]steering.Rule)
	for i := range c.Tunnels {
		tun := &c.Tunnels[i]
		if !tun.IsEnabled() {
			continue
		}
		var peers []core.NodeID
		roles := make(map[core.NodeID]string)
		t.roles[core.NodeID(tun.ID)] = roles
		for j := range tun.Members {
			m := &tun.Members[j]
			if m.IsEnabled() {
				peers = append(peers, core.NodeID(m.PeerID))
				roles[core.NodeID(m.PeerID)] = m.Role
				t.entry = t.entry || m.Role == "exit"
			}
		}
		if len(peers) == 0 || len(tun.Services) == 0 {
			return nil, errUnavailable
		}
		slices.Sort(peers)
		for j := range tun.Services {
			sv := &tun.Services[j]
			if sv.Direction() == "exit" {
				continue
			}
			k := serviceKey{core.NodeID(tun.ID), sv.ID}
			if _, exists := byID[k]; exists || sv.Kind != "port" || len(sv.Protocols) == 0 {
				return nil, errUnavailable
			}
			r := node.PortRule(k.tunnel, peers, sv, nil)
			slices.Sort(r.Protos)
			byID[k] = r
			t.keys = append(t.keys, k)
		}
	}
	if len(t.keys) == 0 {
		return nil, errUnavailable
	}
	sort.Slice(t.keys, func(i, j int) bool {
		a, b := t.keys[i], t.keys[j]
		if a.tunnel != b.tunnel {
			return a.tunnel < b.tunnel
		}
		return a.service < b.service
	})
	for i, k := range t.keys {
		r := byID[k]
		for _, p := range r.Protos {
			id := socketKey{r.TunnelID, r.Bind, r.Port, p}
			if _, exists := t.bySocket[id]; exists {
				return nil, errUnavailable
			}
			t.bySocket[id] = i
		}
		t.rules = append(t.rules, r)
	}
	return t, nil
}

// contains requires unchanged ownership, protocols, destinations and limits
// for every existing service. Both tables are sorted by stable identity.
func (t *routeTable) contains(old *routeTable) bool {
	if t.entry != old.entry || len(t.keys) < len(old.keys) {
		return false
	}
	// A new tunnel can keep entry true even if a member's role was
	// reversed on a previously admitted tunnel.
	for id, roles := range old.roles {
		if !reflect.DeepEqual(t.roles[id], roles) {
			return false
		}
	}
	i := 0
	for j, key := range old.keys {
		for i < len(t.keys) && t.keys[i] != key {
			i++
		}
		if i == len(t.keys) || !reflect.DeepEqual(old.rules[j], t.rules[i]) {
			return false
		}
		i++
	}
	return true
}

// transition permits removal and target edits only on the explicit
// configuration path. Retained sockets keep identity and accounting.
func (t *routeTable) transition(old *routeTable) bool {
	if t.entry != old.entry {
		return false
	}
	prior := make(map[serviceKey]steering.Rule, len(old.keys))
	for i, k := range old.keys {
		prior[k] = old.rules[i]
	}
	for i, k := range t.keys {
		if roles, ok := old.roles[k.tunnel]; ok && !reflect.DeepEqual(roles, t.roles[k.tunnel]) {
			return false
		}
		r := t.rules[i]
		if prev, ok := prior[k]; ok {
			prev.TargetPort = r.TargetPort
			if !reflect.DeepEqual(prev, r) {
				return false
			}
		}
		for _, proto := range r.Protos {
			if idx, ok := old.bySocket[socketKey{k.tunnel, r.Bind, r.Port, proto}]; ok && old.keys[idx] != k {
				return false
			}
		}
	}
	return true
}

// members permits only a peer-set change on the same services.
func (t *routeTable) members(old *routeTable) bool {
	if t.entry != old.entry || !slices.Equal(t.keys, old.keys) {
		return false
	}
	for id, roles := range old.roles {
		for peer, role := range roles {
			if next, ok := t.roles[id][peer]; ok && next != role {
				return false
			}
		}
	}
	for i, r := range old.rules {
		r.Peers = t.rules[i].Peers
		if !reflect.DeepEqual(r, t.rules[i]) {
			return false
		}
	}
	return true
}

func accepts(r steering.Rule, h frame.StreamHeader) bool {
	return !h.Path && h.Dest.IsZero() && len(h.Route) == 0 && h.TargetPort == r.TargetPort && h.Class == r.Class && slices.Contains(r.Protos, h.Proto)
}

func (t *routeTable) openPacket(r steering.Rule, h frame.StreamHeader) ([]byte, error) {
	b, err := h.MarshalBinary()
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, errUnavailable
	}
	i, ok := t.bySocket[socketKey{r.TunnelID, r.Bind, r.Port, h.Proto}]
	if !ok || !accepts(t.rules[i], h) {
		return nil, errUnavailable
	}
	// Preserve the deployed single-service protocol during rolling updates.
	if len(t.rules) == 1 {
		return append([]byte{'o'}, b...), nil
	}
	return append(binary.BigEndian.AppendUint32([]byte{'O'}, uint32(i)), b...), nil
}

func (t *routeTable) readOpen(c io.Reader, op byte) (steering.Rule, frame.StreamHeader, error) {
	var i uint32
	if op == 'O' {
		if err := binary.Read(c, binary.BigEndian, &i); err != nil {
			return steering.Rule{}, frame.StreamHeader{}, err
		}
	} else if op != 'o' || len(t.rules) != 1 {
		return steering.Rule{}, frame.StreamHeader{}, errUnavailable
	}
	if uint64(i) >= uint64(len(t.rules)) {
		return steering.Rule{}, frame.StreamHeader{}, errUnavailable
	}
	r := t.rules[i]
	h, err := frame.ReadStreamHeader(c)
	if err != nil || !accepts(r, h) {
		return steering.Rule{}, frame.StreamHeader{}, errUnavailable
	}
	return r, h, nil
}
