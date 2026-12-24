// Package provision installs a reviewed group of new Linux nodes. HTTP
// clients can select an inventory revision, never supply shell arguments.
package provision

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/serviceprofile"
)

// Host is an approved endpoint. Exit ordering determines failover priority.
type Host struct {
	DataIPs []string    `json:"dataIPs,omitempty"`
	Modes   []string    `json:"modes,omitempty"`
	Lanes   *LanePolicy `json:"lanes,omitempty"`
	ID      string      `json:"id"`
	IP      string      `json:"ip"`
	SSHPort uint16      `json:"sshPort"`
}

// LanePolicy is shared by the draft, installation and upgrade journal.
type LanePolicy = config.LaneOverride

func (p Plan) policy() (string, LanePolicy) {
	routing := p.Routing
	if routing == "" {
		routing = "standby"
	}
	if p.Lanes != nil {
		return routing, *p.Lanes
	}
	return routing, LanePolicy{Active: 2, Ready: 1}
}

// Plan contains only fields that are safe to show to the panel owner.
type Plan struct {
	OmitPrimary   bool           `json:"omitPrimary,omitempty"`
	Services      []FleetService `json:"services,omitempty"`
	Tunnels       []FleetTunnel  `json:"tunnels,omitempty"`
	ExtraModes    []string       `json:"extraModes,omitempty"`
	Routing       string         `json:"routing,omitempty"`
	Lanes         *LanePolicy    `json:"lanes,omitempty"`
	Mode          string         `json:"mode,omitempty"`
	ID            string         `json:"id"`
	Entries       []Host         `json:"entries"`
	Exits         []Host         `json:"exits"`
	TransportPort uint16         `json:"transportPort"`
	ListenPort    uint16         `json:"listenPort"`
	TargetPort    uint16         `json:"targetPort"`
}

// Inventory is local administrator configuration. Never serialize it to a panel.
type Inventory struct {
	Controller   string `json:"controller"`
	Identity     string `json:"identity"`
	KnownHosts   string `json:"knownHosts"`
	AllowDevices bool   `json:"allowDevices,omitempty"`
	Binary       string `json:"binary"`
	Digest       string `json:"sha256"`
	Plans        []Plan `json:"plans"`
	Revision     string `json:"-"`
}

var cleanPath = regexp.MustCompile("^/[a-zA-Z0-9_./-]+$")
var digest = regexp.MustCompile("^[0-9a-f]{64}$")
var controller = regexp.MustCompile(`^https://[a-zA-Z0-9.:\[\]-]+(/[a-zA-Z0-9._/-]*)?$`)

// Load pins the exact inventory revision offered for review.
func Load(path, self string) (*Inventory, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(data) > 65536 {
		return nil, errors.New("cannot read provisioning inventory")
	}
	var v Inventory
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&v) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid provisioning inventory")
	}
	u, err := url.Parse(v.Controller)
	if err != nil || u.Hostname() == "" || !controller.MatchString(v.Controller) || !digest.MatchString(v.Digest) || len(v.Plans) > 64 {
		return nil, errors.New("invalid provisioning controller, binary digest or plan count")
	}
	for _, p := range []string{v.Identity, v.KnownHosts, v.Binary} {
		if !cleanPath.MatchString(p) {
			return nil, errors.New("invalid provisioning path")
		}
	}
	seen := map[string]bool{}
	for i := range v.Plans {
		p := &v.Plans[i]
		if seen[p.ID] {
			return nil, errors.New("duplicate provisioning plan")
		}
		seen[p.ID] = true
		if err := p.validate(self); err != nil {
			return nil, fmt.Errorf("plan %s: %w", p.ID, err)
		}
	}
	v.Revision = fmt.Sprintf("%x", sha256.Sum256(data))
	return &v, nil
}

// Validate checks a submitted group against the same rules as local inventory.
func (p Plan) Validate(self string) error { return p.validate(self) }

func (p Plan) validate(self string) error {
	if _, err := core.ParseNodeID(p.ID); err != nil || len(p.Entries) == 0 || len(p.Exits) == 0 || len(p.Entries)+len(p.Exits) > 16 {
		return errors.New("need a tunnel ID and 2 to 16 servers on two sides")
	}
	routing, lanes := p.policy()
	if !slices.Contains([]string{"standby", "balanced", "low_latency"}, routing) || !lanes.Valid() {
		return errors.New("invalid routing or lane policy")
	}
	seen := map[string]bool{self: true}
	ports := map[uint16]bool{7443: true}
	if e := p.validatePaths(); e != nil {
		return e
	}
	topology, e := p.topology()
	if e != nil {
		return e
	}
	if int(p.TransportPort)+topology.width > 65536 {
		return errors.New("transport ports overflow")
	}
	var list []uint16
	for i := 0; i < topology.width; i++ {
		list = append(list, p.TransportPort+uint16(i))
	}
	for _, port := range list {
		if port < 1024 || ports[port] {
			return errors.New("use distinct unprivileged ports excluding the panel")
		}
		ports[port] = true
	}
	if err := p.validateServices(ports); err != nil {
		return err
	}
	for _, h := range p.hosts() {
		ip, err := netip.ParseAddr(h.IP)
		_, idErr := core.ParseNodeID(h.ID)
		if err != nil || idErr != nil || !ip.IsGlobalUnicast() || ip.Is4In6() || ip.Zone() != "" || ip.String() != h.IP || seen[h.ID] || seen[h.IP] || h.SSHPort == 0 || ports[h.SSHPort] {
			return errors.New("invalid or duplicate host, address or SSH port")
		}
		seen[h.ID], seen[h.IP] = true, true
	}
	return nil
}

// RequiresDevice reports whether the selected method needs network administration.
func (p Plan) RequiresDevice() bool {
	for _, method := range p.methods() {
		f := serviceprofile.FamilyFor(method)
		if f != "" && f != serviceprofile.Carrier && f != serviceprofile.Datagram || rawCarrier(method) {
			return true
		}
	}
	return false
}

func (p Plan) hosts() []Host { return append(append([]Host{}, p.Exits...), p.Entries...) }

// Config builds one side with public keys only. The identity never leaves its host.
func (p Plan) Config(h Host, keys map[string]string) ([]byte, error) {
	layouts, err := p.compile()
	if err != nil {
		return nil, err
	}
	return p.render(h, keys, layouts[h.ID])
}

func (p Plan) render(h Host, keys map[string]string, l *layout) ([]byte, error) {
	if l == nil {
		return nil, errors.New("unknown host")
	}
	exit := false
	for _, x := range p.Exits {
		if x.ID == h.ID {
			exit = true
		}
	}
	var b, members strings.Builder
	fmt.Fprintf(&b, `schema_version = 2
[node]
id = %q
role = "relay"
identity_key_file = "identity.key"
[api]
listen = "127.0.0.1:7443"
data_dir = "."
[panel_integration]
target_host = "127.0.0.1"
preserve_client_ip = "none"
[session]
version = 2
probe_interval = "500ms"
`, h.ID)
	peers, role, bind := p.Exits, "exit", "0.0.0.0"
	if exit {
		peers, role, bind = p.Entries, "entry", "127.0.0.1"
		for _, ep := range l.listen {
			fmt.Fprintf(&b, "[[transport_listen]]\ntransport = %q\nport = %d\n%s", ep.name, ep.port, ep.options)
		}
	}
	for i, peer := range peers {
		fmt.Fprintf(&b, "[[peers]]\nid = %q\npublic_key = %q\n", peer.ID, keys[peer.ID])
		if !exit {
			pools(&b, h, peer)
			for _, ep := range l.dial[peer.ID] {
				fmt.Fprintf(&b, "[[peers.endpoints]]\ntransport = %q\nports = [%d]\n%s", ep.name, ep.port, ep.options)
			}
		}
		fmt.Fprintf(&members, "[[tunnels.members]]\npeer_id = %q\nrole = %q\npriority = %d\n", peer.ID, role, i+1)
		if h.Lanes != nil || peer.Lanes != nil {
			l := p.pairLanes(h, peer)
			fmt.Fprintf(&members, "lanes = { active = %d, warm = %d, ready = %d, adaptive = %t }\n", l.Active, l.Warm, l.Ready, l.Adaptive)
		}
	}
	for _, t := range p.allTunnels() {
		q := p
		if t.Routing != "" {
			q.Routing = t.Routing
		}
		if t.Lanes != nil {
			q.Lanes = t.Lanes
		}
		routing, lanes := q.policy()
		fmt.Fprintf(&b, `[[tunnels]]
id = %q
mode = "relay"
[tunnels.policy]
routing = %q
min_ready_lanes = %d
target_active_lanes = %d
warm_standby_lanes = %d
max_total_lanes = %d
adaptive_lanes = %t
%s`, t.ID, routing, lanes.Ready, lanes.Active, lanes.Warm, lanes.Active+lanes.Warm, lanes.Adaptive, members.String())
		for _, sv := range t.Services {
			proto := `"tcp","udp"`
			if sv.Protocol == "tcp" || sv.Protocol == "udp" {
				proto = fmt.Sprintf("%q", sv.Protocol)
			}
			fmt.Fprintf(&b, `[[tunnels.services]]
id = %q
kind = "port"
bind = %q
port = %d
target_port = %d
protocols = [%s]
`, sv.ID, bind, sv.ListenPort, sv.TargetPort, proto)
		}
	}
	raw := []byte(b.String())
	_, err := config.Parse(raw)
	return raw, err
}
