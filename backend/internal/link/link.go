// Package link builds and applies signed "marmot://pair.<payload>.<sig>"
// setup URIs for symmetric two-server public-key pairing across CLI and Web UI.
package link

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/serviceprofile"
	"marmot/internal/transport/rawip"
	"marmot/internal/transport/udp"
)

const (
	// Prefix starts every Marmot pairing URI.
	Prefix = "marmot://pair."
	// LinkTTL bounds how long a signed pairing URI stays valid after issuance.
	LinkTTL = 10 * time.Minute
	// maxClockSkew tolerates minor wall-clock drift between two servers.
	maxClockSkew = 2 * time.Minute
)

// ErrInvalidLink is returned when a pairing URI is malformed, expired, or fails Ed25519 verification.
var ErrInvalidLink = errors.New("link: malformed, expired, or untrusted marmot:// pairing URI")

// PortMapping describes one user port or port range forwarded by a tunnel.
type PortMapping struct {
	Port       uint16   `json:"port"`
	TargetPort uint16   `json:"targetPort,omitempty"`
	VIP        bool     `json:"vip,omitempty"`
	Protocols  []string `json:"protocols,omitempty"`
}

// TunnelSpec is the input from the 4-Step Wizard or CLI `marmot link create`.
type TunnelSpec struct {
	Name       string        `json:"name"`
	Topology   string        `json:"topology"` // reverse | bidir | multihop | smartexit
	Preset     string        `json:"preset"`   // allweather | maxspeed | stealth | cdn | custom
	Carriers   []string      `json:"carriers,omitempty"`
	PublicHost string        `json:"publicHost,omitempty"`
	RemoteHost string        `json:"remoteHost,omitempty"`
	Ports      []PortMapping `json:"ports,omitempty"`
	ProxyV2    bool          `json:"proxyV2"`
}

// ListenerSpec is the JSON-serializable form of an inter-node listener inside Envelope.
type ListenerSpec struct {
	Transport string           `json:"transport"`
	Port      uint16           `json:"port,omitempty"`
	PortRange config.PortRange `json:"portRange,omitzero"`
	Options   map[string]any   `json:"options,omitempty"`
}

// Envelope is the Ed25519-signed payload inside a marmot://pair URI.
// Private identity keys or seeds are never included (ADR-0004): each node
// publishes only its own real Ed25519 public key.
type Envelope struct {
	V              int            `json:"v"`
	InitiatorID    string         `json:"id"`
	InitiatorKey   string         `json:"pk"`
	InitiatorAddrs []string       `json:"addrs,omitempty"`
	TargetID       string         `json:"target,omitempty"`
	SlotID         string         `json:"slot,omitempty"`
	IsReply        bool           `json:"reply,omitempty"`
	Topology       string         `json:"topo"`
	Preset         string         `json:"preset"`
	ProxyV2        bool           `json:"proxyV2,omitempty"`
	Listeners      []ListenerSpec `json:"listeners,omitempty"`
	Nonce          string         `json:"nonce"`
	IssuedAt       int64          `json:"iat"`
}

// ReplayKey returns a SHA-256 hex fingerprint identifying this signed envelope
// for one-time replay prevention without retaining any secret payload bytes.
func ReplayKey(env Envelope) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s|%s|%s|%d", env.InitiatorID, env.InitiatorKey, env.Nonce, env.IssuedAt)
	return hex.EncodeToString(h.Sum(nil))
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// BuildTunnel applies spec to cfg (configuring listeners, steering, and an
// awaiting peer slot with public_key = "pending") and returns a signed
// marmot://pair URI for the remote server.
func BuildTunnel(cfg *config.Config, localPub ed25519.PublicKey, sign func([]byte) []byte, spec TunnelSpec) (string, error) {
	return BuildTunnelAt(cfg, localPub, sign, spec, time.Now())
}

// BuildTunnelAt is BuildTunnel with an explicit issuance timestamp for testing.
func BuildTunnelAt(cfg *config.Config, localPub ed25519.PublicKey, sign func([]byte) []byte, spec TunnelSpec, now time.Time) (string, error) {
	if _, err := core.ParseNodeID(spec.Name); err != nil {
		return "", fmt.Errorf("tunnel name: %w", err)
	}
	if spec.Name == cfg.Node.ID {
		return "", errors.New("tunnel name cannot equal this node's id")
	}

	maskSecret, err := randomHex(12)
	if err != nil {
		return "", err
	}
	nonce, err := randomHex(12)
	if err != nil {
		return "", err
	}

	carriers := carriersForPreset(spec.Preset, spec.Carriers)
	if spec.Preset == "custom" && len(spec.Carriers) == 0 {
		return "", errors.New("select at least one carrier")
	}
	for _, c := range carriers {
		switch c {
		case "https", "http2", "masque":
			if !hasTransportListener(cfg, c) {
				return "", fmt.Errorf("configure a %s listener with a local certificate first", c)
			}
		case "ws", "ws-plain", "kcp", "kcp-fec", "quic", "quicv2", "tcp", "udp", "tls", "cover", "tide", "grpc", "faketcp", "icmp", "dns", "ssh":
		default:
			if rawip.Is(c) || udpLook(c) != "" {
				continue
			}
			return "", fmt.Errorf("unknown carrier %q", c)
		}
	}
	usedPorts := collectUsedPorts(cfg, spec.Ports)
	listeners := ensureListeners(cfg, carriers, maskSecret, usedPorts)

	applySteering(cfg, spec)

	peer := config.Peer{
		ID:        spec.Name,
		PublicKey: config.PendingPublicKey,
		Weight:    5,
	}
	if spec.Topology != "reverse" && strings.TrimSpace(spec.RemoteHost) != "" {
		addr, err := netip.ParseAddr(strings.TrimSpace(spec.RemoteHost))
		if err != nil {
			return "", fmt.Errorf("remote host %q: %w", spec.RemoteHost, err)
		}
		if addr.Is4() {
			peer.IPv4Pool = []string{addr.String()}
		} else {
			peer.IPv6Pool = []string{addr.String()}
		}
		peer.Endpoints = endpointsFromListeners(listeners, "both")
	}
	upsertPeer(cfg, peer)

	addrs := resolveInitiatorAddrs(cfg, spec.PublicHost)
	env := Envelope{
		V:              2,
		InitiatorID:    cfg.Node.ID,
		InitiatorKey:   config.FormatPublicKey(localPub),
		InitiatorAddrs: addrs,
		TargetID:       spec.Name,
		Topology:       defaultStr(spec.Topology, "reverse"),
		Preset:         defaultStr(spec.Preset, "allweather"),
		ProxyV2:        spec.ProxyV2,
		Listeners:      toListenerSpecs(listeners),
		Nonce:          nonce,
		IssuedAt:       now.Unix(),
	}
	return signEnvelope(env, sign)
}

// ExportPeerLink generates a signed marmot://pair URI advertising this node's
// real public key and active listeners for an existing peer ID.
func ExportPeerLink(cfg *config.Config, localPub ed25519.PublicKey, sign func([]byte) []byte, peerID string) (string, error) {
	return ExportPeerLinkAt(cfg, localPub, sign, peerID, time.Now())
}

// ExportPeerLinkAt is ExportPeerLink with an explicit issuance timestamp.
func ExportPeerLinkAt(cfg *config.Config, localPub ed25519.PublicKey, sign func([]byte) []byte, peerID string, now time.Time) (string, error) {
	return exportLink(cfg, localPub, sign, peerID, "", false, now)
}

// ExportReplyLink generates the signed second-leg return URI answering reqEnv,
// binding TargetID to reqEnv.InitiatorID and SlotID to reqEnv.TargetID so the
// initiator matches the exact pending tunnel slot unambiguously.
func ExportReplyLink(cfg *config.Config, localPub ed25519.PublicKey, sign func([]byte) []byte, reqEnv Envelope) (string, error) {
	return ExportReplyLinkAt(cfg, localPub, sign, reqEnv, time.Now())
}

// ExportReplyLinkAt is ExportReplyLink with an explicit issuance timestamp.
func ExportReplyLinkAt(cfg *config.Config, localPub ed25519.PublicKey, sign func([]byte) []byte, reqEnv Envelope, now time.Time) (string, error) {
	return exportLink(cfg, localPub, sign, reqEnv.InitiatorID, reqEnv.TargetID, true, now)
}

func exportLink(cfg *config.Config, localPub ed25519.PublicKey, sign func([]byte) []byte, peerID, slotID string, isReply bool, now time.Time) (string, error) {
	nonce, err := randomHex(12)
	if err != nil {
		return "", err
	}
	topo := "bidir"
	listeners := toListenerSpecs(cfg.TransportListen)
	for i := range cfg.Peers {
		p := &cfg.Peers[i]
		if p.ID != peerID {
			continue
		}
		if len(p.Endpoints) == 0 {
			// Re-exporting a reverse-tunnel invitation from the listening node.
			topo = "reverse"
		} else if allOutbound(p.Endpoints) {
			// Exporting the return confirmation link from a reverse dialer:
			// the initiator should only pin our public key, not dial us back.
			topo = "reverse_ack"
			listeners = nil
		}
		break
	}
	env := Envelope{
		V:              2,
		InitiatorID:    cfg.Node.ID,
		InitiatorKey:   config.FormatPublicKey(localPub),
		InitiatorAddrs: resolveInitiatorAddrs(cfg, ""),
		TargetID:       peerID,
		SlotID:         slotID,
		IsReply:        isReply,
		Topology:       topo,
		Preset:         "allweather",
		ProxyV2:        cfg.PanelIntegration.PreserveClientIP == "proxy_v2",
		Listeners:      listeners,
		Nonce:          nonce,
		IssuedAt:       now.Unix(),
	}
	return signEnvelope(env, sign)
}

func signEnvelope(env Envelope, sign func([]byte) []byte) (string, error) {
	body, err := json.Marshal(env)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return Prefix + enc.EncodeToString(body) + "." + enc.EncodeToString(sign(body)), nil
}

func allOutbound(eps []config.Endpoint) bool {
	if len(eps) == 0 {
		return false
	}
	for i := range eps {
		if eps[i].Direction != "" && eps[i].Direction != "outbound" {
			return false
		}
	}
	return true
}

// ParseURI verifies a marmot://pair.<payload>.<sig> URI against wall-clock time
// and returns its Envelope.
func ParseURI(uri string) (Envelope, error) {
	return ParseURIAt(uri, time.Now())
}

// ParseURIAt verifies signature and TTL against now.
func ParseURIAt(uri string, now time.Time) (Envelope, error) {
	trimmed := strings.Trim(strings.TrimSpace(uri), "'\"")
	rest, ok := strings.CutPrefix(trimmed, Prefix)
	if !ok {
		return Envelope{}, ErrInvalidLink
	}
	bodyB64, sigB64, ok := strings.Cut(rest, ".")
	if !ok {
		return Envelope{}, ErrInvalidLink
	}
	enc := base64.RawURLEncoding
	body, err1 := enc.DecodeString(bodyB64)
	sig, err2 := enc.DecodeString(sigB64)
	if err1 != nil || err2 != nil {
		return Envelope{}, ErrInvalidLink
	}
	var env Envelope
	if err := json.Unmarshal(body, &env); err != nil || env.V != 2 {
		return Envelope{}, ErrInvalidLink
	}
	if _, err := core.ParseNodeID(env.InitiatorID); err != nil {
		return Envelope{}, ErrInvalidLink
	}
	pub, err := config.ParsePublicKey(env.InitiatorKey)
	if err != nil || !ed25519.Verify(pub, body, sig) {
		return Envelope{}, ErrInvalidLink
	}
	if env.IssuedAt <= 0 {
		return Envelope{}, ErrInvalidLink
	}
	age := now.Sub(time.Unix(env.IssuedAt, 0))
	if age > LinkTTL || age < -maxClockSkew {
		return Envelope{}, fmt.Errorf("%w: pairing link expired", ErrInvalidLink)
	}
	return env, nil
}

// ApplyEnvelope imports the initiator of a verified Envelope as a peer on cfg.
// It never mutates cfg.Node.ID or cfg.Node.IdentityKeyFile (ADR-0004).
func ApplyEnvelope(cfg *config.Config, env Envelope) error {
	for _, ls := range env.Listeners {
		if serviceprofile.Managed(ls.Transport) {
			return errors.New("managed profiles must be configured locally")
		}
	}
	if cfg.Node.ID != "" && env.InitiatorID == cfg.Node.ID {
		return errors.New("cannot pair a node with its own pairing link")
	}

	isReturnLeg := env.IsReply || env.Topology == "reverse_ack"
	if isReturnLeg {
		if cfg.Node.ID != "" && env.TargetID != "" && env.TargetID != cfg.Node.ID {
			return fmt.Errorf("return pairing link was issued for %q, not this node (%q)", env.TargetID, cfg.Node.ID)
		}
		idx, err := findReplyPeerIndex(cfg, env)
		if err != nil {
			return err
		}
		return bindExistingPeer(cfg, idx, env)
	}

	// Non-reply link: if a peer with this exact InitiatorID already exists
	// (or matches a single pending slot addressed to this node), update it.
	if idx := findExactOrTargetedPending(cfg, env); idx >= 0 {
		return bindExistingPeer(cfg, idx, env)
	}

	if env.Topology == "smartexit" && len(cfg.Peers) == 0 {
		cfg.Node.Role = "exit"
	} else if cfg.Node.Role == "" {
		cfg.Node.Role = "hybrid"
	}
	if env.ProxyV2 {
		cfg.PanelIntegration.PreserveClientIP = "proxy_v2"
	} else if cfg.PanelIntegration.PreserveClientIP == "" {
		cfg.PanelIntegration.PreserveClientIP = "none"
	}
	if env.Topology == "multihop" {
		cfg.Relay.AllowTransit = true
	}

	dir := "both"
	switch env.Topology {
	case "reverse":
		dir = "outbound"
	default:
		used := collectUsedPorts(cfg, nil)
		for _, ls := range env.Listeners {
			tl := config.TransportListen{
				Transport: ls.Transport,
				Port:      ls.Port,
				PortRange: ls.PortRange,
				Options:   pairingOptions(ls.Options),
			}
			if tl.Transport == "https" || tl.Transport == "http2" || tl.Transport == "masque" || hasTransportListener(cfg, listenerMode(tl.Transport, tl.Options)) {
				continue
			}
			if tl.Port > 0 {
				if portUsed(used, tl) {
					tl.Port = freeSinglePort(used, tl.Port+1)
				} else {
					used[tl.Port] = true
				}
			} else if portUsed(used, tl) {
				continue
			}
			cfg.TransportListen = append(cfg.TransportListen, tl)
		}
	}

	peer := config.Peer{
		ID:        env.InitiatorID,
		PublicKey: env.InitiatorKey,
		Weight:    5,
	}
	setPeerAddresses(&peer, env.InitiatorAddrs)
	if (len(peer.IPv4Pool) > 0 || len(peer.IPv6Pool) > 0) && len(env.Listeners) > 0 {
		peer.Endpoints = endpointsFromListeners(fromListenerSpecs(env.Listeners), dir)
	}
	upsertPeer(cfg, peer)
	cfg.ApplyDefaults()
	return nil
}

func bindExistingPeer(cfg *config.Config, idx int, env Envelope) error {
	for j := range cfg.Peers {
		if j != idx && cfg.Peers[j].ID == env.InitiatorID {
			return fmt.Errorf("cannot rename pending tunnel to %q: a peer with that id already exists", env.InitiatorID)
		}
	}
	existing := &cfg.Peers[idx]
	oldID := existing.ID
	existing.ID = env.InitiatorID
	existing.PublicKey = env.InitiatorKey
	if oldID != env.InitiatorID {
		renameSteeringPeer(cfg, oldID, env.InitiatorID)
	}
	if env.Topology != "reverse_ack" {
		setPeerAddresses(existing, env.InitiatorAddrs)
		if len(env.Listeners) > 0 && (len(existing.IPv4Pool) > 0 || len(existing.IPv6Pool) > 0) {
			dir := "both"
			if env.Topology == "reverse" {
				dir = "outbound"
			}
			existing.Endpoints = endpointsFromListeners(fromListenerSpecs(env.Listeners), dir)
		}
	}
	cfg.ApplyDefaults()
	return nil
}

func findReplyPeerIndex(cfg *config.Config, env Envelope) (int, error) {
	// 1. Exact SlotID match on a pending peer (handles multiple concurrent wizards).
	if env.SlotID != "" {
		for i := range cfg.Peers {
			if cfg.Peers[i].ID == env.SlotID && config.IsPendingPublicKey(cfg.Peers[i].PublicKey) {
				return i, nil
			}
		}
	}
	// 2. Exact InitiatorID match on an existing peer.
	for i := range cfg.Peers {
		if cfg.Peers[i].ID == env.InitiatorID {
			return i, nil
		}
	}
	// 3. Fallback when SlotID was not carried (e.g. manual ExportPeerLink):
	// succeed only if there is a single unambiguous pending slot and TargetID matches.
	if env.SlotID == "" && (cfg.Node.ID == "" || env.TargetID == cfg.Node.ID) {
		pendingIdx := -1
		for i := range cfg.Peers {
			if config.IsPendingPublicKey(cfg.Peers[i].PublicKey) {
				if pendingIdx >= 0 {
					return -1, errors.New("multiple pending tunnels exist; export the return link from the join response")
				}
				pendingIdx = i
			}
		}
		if pendingIdx >= 0 {
			return pendingIdx, nil
		}
	}
	return -1, fmt.Errorf("no matching pending tunnel found for return link from %q", env.InitiatorID)
}

func findExactOrTargetedPending(cfg *config.Config, env Envelope) int {
	for i := range cfg.Peers {
		if cfg.Peers[i].ID == env.InitiatorID {
			return i
		}
	}
	if cfg.Node.ID != "" && env.TargetID == cfg.Node.ID {
		pendingIdx := -1
		for i := range cfg.Peers {
			if config.IsPendingPublicKey(cfg.Peers[i].PublicKey) {
				if pendingIdx >= 0 {
					return -1
				}
				pendingIdx = i
			}
		}
		return pendingIdx
	}
	return -1
}

func renameSteeringPeer(cfg *config.Config, oldID, newID string) {
	for port, peers := range cfg.Steering.PortPeers {
		for i := range peers {
			if peers[i] == oldID {
				peers[i] = newID
			}
		}
		cfg.Steering.PortPeers[port] = peers
	}
}

func setPeerAddresses(peer *config.Peer, addrs []string) {
	if len(addrs) == 0 {
		return
	}
	var v4, v6 []string
	for _, a := range addrs {
		if ip, err := netip.ParseAddr(a); err == nil {
			if ip.Is4() {
				if !slices.Contains(v4, ip.String()) {
					v4 = append(v4, ip.String())
				}
			} else if !slices.Contains(v6, ip.String()) {
				v6 = append(v6, ip.String())
			}
		}
	}
	if len(v4) > 0 {
		peer.IPv4Pool = v4
	}
	if len(v6) > 0 {
		peer.IPv6Pool = v6
	}
}

// Certificate locations and trust roots are local deployment settings.
func pairingOptions(opts map[string]any) map[string]any {
	out := maps.Clone(opts)
	for _, key := range []string{"cert_file", "key_file", "ca_pem", "ech_key"} {
		delete(out, key)
	}
	return out
}
func listenerMode(name string, opts map[string]any) string {
	if name == "ws" && opts["tls"] == false {
		return "ws-plain"
	}
	if name == "kcp" && opts["kcp_fec"] == true {
		return "kcp-fec"
	}
	if l, _ := opts["look"].(string); name == "udp" && l != "" {
		return "udp-" + l
	}
	return name
}

// udpLook returns the look of a carrier such as udp-srtp, "" for others.
func udpLook(carrier string) string {
	if l, ok := strings.CutPrefix(carrier, "udp-"); ok && slices.Contains(udp.Looks(), l) {
		return l
	}
	return ""
}
func toListenerSpecs(tls []config.TransportListen) []ListenerSpec {
	out := make([]ListenerSpec, 0, len(tls))
	for _, tl := range tls {
		if serviceprofile.Managed(tl.Transport) {
			continue
		}
		out = append(out, ListenerSpec{
			Transport: tl.Transport,
			Port:      tl.Port,
			PortRange: tl.PortRange,
			Options:   pairingOptions(tl.Options),
		})
	}
	return out
}

func fromListenerSpecs(lss []ListenerSpec) []config.TransportListen {
	out := make([]config.TransportListen, len(lss))
	for i, ls := range lss {
		out[i] = config.TransportListen{
			Transport: ls.Transport,
			Port:      ls.Port,
			PortRange: ls.PortRange,
			Options:   pairingOptions(ls.Options),
		}
	}
	return out
}

func carriersForPreset(preset string, custom []string) []string {
	if preset == "custom" && len(custom) > 0 {
		return custom
	}
	switch preset {
	case "maxspeed":
		return []string{"udp", "quic"}
	case "stealth":
		return []string{"tls", "cover", "tcp"}
	case "cdn":
		return []string{"ws", "grpc"}
	default: // allweather
		return []string{"udp", "tls"}
	}
}

func collectUsedPorts(cfg *config.Config, extra []PortMapping) map[uint16]bool {
	used := map[uint16]bool{22: true}
	for _, p := range cfg.Steering.TunneledPorts {
		used[p] = true
	}
	for _, p := range cfg.Steering.VIPControlPorts {
		used[p] = true
	}
	for _, p := range extra {
		if p.Port > 0 {
			used[p.Port] = true
		}
	}
	for _, addr := range []string{cfg.API.Listen, cfg.Telemetry.MetricsListen} {
		if _, ps, err := net.SplitHostPort(addr); err == nil {
			if n, err := strconv.ParseUint(ps, 10, 16); err == nil {
				used[uint16(n)] = true
			}
		}
	}
	for _, tl := range cfg.TransportListen {
		if tl.Port > 0 {
			used[tl.Port] = true
		} else if !tl.PortRange.IsZero() {
			for p := tl.PortRange.Lo; p <= tl.PortRange.Hi; p++ {
				used[p] = true
			}
		}
	}
	return used
}

func portUsed(used map[uint16]bool, tl config.TransportListen) bool {
	if tl.Port > 0 {
		return used[tl.Port]
	}
	for p := tl.PortRange.Lo; p <= tl.PortRange.Hi; p++ {
		if used[p] {
			return true
		}
	}
	return false
}

// PairingCertificates lists configured certificate-based pairing modes.
func PairingCertificates(cfg *config.Config) []string {
	ready := []string{}
	for _, name := range []string{"https", "http2", "masque"} {
		if hasTransportListener(cfg, name) {
			ready = append(ready, name)
		}
	}
	return ready
}

func hasTransportListener(cfg *config.Config, tr string) bool {
	for _, tl := range cfg.TransportListen {
		if listenerMode(tl.Transport, tl.Options) == tr {
			return true
		}
	}
	return false
}

func freeSinglePort(used map[uint16]bool, start uint16) uint16 {
	p := start
	for used[p] {
		p++
	}
	used[p] = true
	return p
}

func ensureListeners(cfg *config.Config, carriers []string, maskSecret string, used map[uint16]bool) []config.TransportListen {
	var out []config.TransportListen
	for _, tr := range carriers {
		var existing *config.TransportListen
		for i := range cfg.TransportListen {
			if listenerMode(cfg.TransportListen[i].Transport, cfg.TransportListen[i].Options) == tr {
				existing = &cfg.TransportListen[i]
				break
			}
		}
		if existing != nil {
			out = append(out, *existing)
			continue
		}
		var tl config.TransportListen
		if strings.HasPrefix(tr, "raw-") {
			// The port is only a label, but both ends need the same one.
			tl = config.TransportListen{Transport: tr, Port: freeSinglePort(used, 43000), Options: map[string]any{"mask": maskSecret}}
		}
		if l := udpLook(tr); l != "" {
			tl = config.TransportListen{Transport: "udp", Port: freeSinglePort(used, 41000), Options: map[string]any{"mask": maskSecret, "pad_max": 32, "look": l}}
		}
		switch tr {
		case "udp":
			p := freeSinglePort(used, 41000)
			tl = config.TransportListen{Transport: "udp", Port: p, Options: map[string]any{"mask": maskSecret, "pad_max": 32}}
		case "faketcp":
			tl = config.TransportListen{Transport: tr, Port: freeSinglePort(used, 8443), Options: map[string]any{"mask": maskSecret}}
		case "icmp":
			tl = config.TransportListen{Transport: tr, Port: freeSinglePort(used, 43000), Options: map[string]any{"mask": maskSecret}}
		case "dns":
			tl = config.TransportListen{Transport: tr, Port: freeSinglePort(used, 53), Options: map[string]any{"mask": maskSecret, "pad_max": 0}}
		case "ssh":
			tl = config.TransportListen{Transport: tr, Port: freeSinglePort(used, 2222)}
		case "kcp", "kcp-fec":
			tl = config.TransportListen{Transport: "kcp", Port: freeSinglePort(used, 42000)}
			if tr == "kcp-fec" {
				tl.Options = map[string]any{"kcp_fec": true}
			}
		case "ws-plain":
			tl = config.TransportListen{Transport: "ws", Port: freeSinglePort(used, 2082), Options: map[string]any{"tls": false, "path": "/ws"}}
		case "quic", "quicv2":
			p := freeSinglePort(used, 40000)
			tl = config.TransportListen{Transport: tr, Port: p}
		case "ws":
			p := freeSinglePort(used, 2083)
			tl = config.TransportListen{Transport: "ws", Port: p, Options: map[string]any{"path": "/ws", "decoy": "nginx"}}
		case "grpc":
			p := freeSinglePort(used, 2087)
			tl = config.TransportListen{Transport: "grpc", Port: p, Options: map[string]any{"service": "api.v1.Sync", "decoy": "nginx"}}
		case "cover":
			p := freeSinglePort(used, 8088)
			tl = config.TransportListen{Transport: "cover", Port: p, Options: map[string]any{"path": "/v1/logs", "decoy": "nginx"}}
		case "tide":
			p := freeSinglePort(used, 8089)
			tl = config.TransportListen{Transport: "tide", Port: p, Options: map[string]any{"decoy": "nginx"}}
		case "tcp":
			p := freeSinglePort(used, 9440)
			tl = config.TransportListen{Transport: "tcp", Port: p, Options: map[string]any{"mask": maskSecret}}
		case "tls":
			p := freeSinglePort(used, 9443)
			tl = config.TransportListen{Transport: "tls", Port: p}
		}
		cfg.TransportListen = append(cfg.TransportListen, tl)
		out = append(out, tl)
	}
	return out
}

func endpointsFromListeners(listeners []config.TransportListen, dir string) []config.Endpoint {
	var eps []config.Endpoint
	for _, tl := range listeners {
		ep := config.Endpoint{Transport: tl.Transport, Direction: dir}
		if tl.Port > 0 {
			ep.Ports = []uint16{tl.Port}
		} else {
			ep.PortRange = tl.PortRange
		}
		opts := map[string]any{}
		for _, k := range []string{"sni", "path", "service", "tls", "alpn", "mask", "pad_max", "look", "kcp_fec", "kcp_obfs", "tls_record", "text", "decoy_sni", "quic_obfs", "socks", "dscp", "chameleon", "desync", "domain"} {
			if v, ok := tl.Options[k]; ok {
				opts[k] = v
			}
		}
		if tl.Transport == "tls" || tl.Transport == "ws" || tl.Transport == "grpc" {
			opts["fingerprint"] = "chrome"
			opts["frag_bytes"] = 24
			if opts["sni"] != nil {
				opts["frag_sni"] = true
			}
		}
		if len(opts) > 0 {
			ep.Options = opts
		}
		eps = append(eps, ep)
	}
	return eps
}

func applySteering(cfg *config.Config, spec TunnelSpec) {
	if spec.Topology == "smartexit" {
		cfg.Node.Role = "hybrid"
		cfg.SOCKS5.Enabled = true
		if cfg.SOCKS5.Listen == "" {
			cfg.SOCKS5.Listen = "127.0.0.1:1080"
		}
	}
	if spec.ProxyV2 {
		cfg.PanelIntegration.PreserveClientIP = "proxy_v2"
	}
	for _, pm := range spec.Ports {
		if pm.Port == 0 {
			continue
		}
		if pm.VIP {
			if !slices.Contains(cfg.Steering.VIPControlPorts, pm.Port) && !slices.Contains(cfg.Steering.TunneledPorts, pm.Port) {
				cfg.Steering.VIPControlPorts = append(cfg.Steering.VIPControlPorts, pm.Port)
			}
		} else {
			if !slices.Contains(cfg.Steering.TunneledPorts, pm.Port) && !slices.Contains(cfg.Steering.VIPControlPorts, pm.Port) {
				cfg.Steering.TunneledPorts = append(cfg.Steering.TunneledPorts, pm.Port)
			}
		}
		key := strconv.Itoa(int(pm.Port))
		if pm.TargetPort > 0 && pm.TargetPort != pm.Port {
			if cfg.Steering.PortMap == nil {
				cfg.Steering.PortMap = map[string]uint16{}
			}
			cfg.Steering.PortMap[key] = pm.TargetPort
		}
		if len(pm.Protocols) > 0 {
			if cfg.Steering.PortProtocols == nil {
				cfg.Steering.PortProtocols = map[string][]string{}
			}
			cfg.Steering.PortProtocols[key] = pm.Protocols
		}
		if cfg.Steering.PortPeers == nil {
			cfg.Steering.PortPeers = map[string][]string{}
		}
		if !slices.Contains(cfg.Steering.PortPeers[key], spec.Name) {
			cfg.Steering.PortPeers[key] = append(cfg.Steering.PortPeers[key], spec.Name)
		}
	}
}

func upsertPeer(cfg *config.Config, peer config.Peer) {
	for i := range cfg.Peers {
		if cfg.Peers[i].ID == peer.ID {
			cfg.Peers[i] = peer
			return
		}
	}
	cfg.Peers = append(cfg.Peers, peer)
}

func resolveInitiatorAddrs(cfg *config.Config, publicHost string) []string {
	var out []string
	if h := strings.TrimSpace(publicHost); h != "" {
		if ip, err := netip.ParseAddr(h); err == nil {
			out = append(out, ip.String())
		}
	}
	for _, ip := range cfg.Local.IPv4Pool {
		if !slices.Contains(out, ip) {
			out = append(out, ip)
		}
	}
	if len(out) == 0 {
		if ip := detectOutboundIP(); ip != "" {
			out = append(out, ip)
		}
	}
	return out
}

func detectOutboundIP() string {
	ifaces, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range ifaces {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() {
			continue
		}
		if ip, ok := netip.AddrFromSlice(ipNet.IP); ok {
			ip = ip.Unmap()
			if ip.Is4() && !ip.IsLinkLocalUnicast() {
				return ip.String()
			}
		}
	}
	return ""
}

func defaultStr(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
