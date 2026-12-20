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

// The listener set is immutable across a live binary upgrade. The service
// identity, not the target port, determines the index on the private socket.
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
	keys     []serviceKey
	rules    []steering.Rule
	bySocket map[socketKey]int
	entry    bool
}

func compileRoutes(c *config.Config) (*routeTable, error) {
	t := &routeTable{bySocket: make(map[socketKey]int)}
	byID := make(map[serviceKey]steering.Rule)
	for i := range c.Tunnels {
		tun := &c.Tunnels[i]
		if !tun.IsEnabled() {
			continue
		}
		var peers []core.NodeID
		for j := range tun.Members {
			m := &tun.Members[j]
			if m.IsEnabled() {
				peers = append(peers, core.NodeID(m.PeerID))
				t.entry = t.entry || m.Role == "exit"
			}
		}
		if len(peers) == 0 || len(tun.Services) == 0 {
			return nil, errUnavailable
		}
		slices.Sort(peers)
		for j := range tun.Services {
			sv := &tun.Services[j]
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

func (t *routeTable) compatible(raw []byte) bool {
	loaded, err := config.Parse(raw)
	if err != nil {
		return false
	}
	next, err := compileRoutes(loaded.Config)
	return err == nil && t.entry == next.entry && slices.Equal(t.keys, next.keys) && reflect.DeepEqual(t.rules, next.rules)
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
