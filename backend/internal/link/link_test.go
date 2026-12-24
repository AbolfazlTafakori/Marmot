package link

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/session"
	"marmot/internal/transport"
	_ "marmot/internal/transport/tls"
	"marmot/internal/transport/udp"
)

func assertNoSeedInURI(t *testing.T, uri string) {
	t.Helper()
	rest, ok := strings.CutPrefix(uri, Prefix)
	if !ok {
		t.Fatalf("missing prefix in %q", uri)
	}
	bodyB64, _, ok := strings.Cut(rest, ".")
	if !ok {
		t.Fatalf("missing signature separator in %q", uri)
	}
	raw, err := base64.RawURLEncoding.DecodeString(bodyB64)
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	for k := range m {
		if strings.Contains(strings.ToLower(k), "seed") {
			t.Fatalf("pairing envelope leaked private seed field %q: %s", k, string(raw))
		}
	}
}

func TestSymmetricReversePairingAndRealNoiseSession(t *testing.T) {
	now := time.Now()
	iranID, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	kharejID, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	var iranCfg config.Config
	iranCfg.Node.ID = "iran-edge-01"
	iranCfg.Node.Role = "relay"
	iranCfg.Node.IdentityKeyFile = "/etc/marmot/iran.key"
	iranCfg.ApplyDefaults()

	uriA, err := BuildTunnelAt(&iranCfg, iranID.PublicKey(), iranID.Sign, TunnelSpec{
		Name:       "de-fra-placeholder",
		Topology:   "reverse",
		Preset:     "allweather",
		PublicHost: "127.0.0.1",
		Ports:      []PortMapping{{Port: 443, TargetPort: 443}, {Port: 8443, TargetPort: 18443, VIP: true}},
		ProxyV2:    true,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	assertNoSeedInURI(t, uriA)

	if errs := iranCfg.Validate(); countErrors(errs) > 0 {
		t.Fatalf("iran pending config invalid: %v", errs)
	}
	if !config.IsPendingPublicKey(iranCfg.Peers[0].PublicKey) {
		t.Fatalf("expected pending public key before return leg, got %q", iranCfg.Peers[0].PublicKey)
	}

	envA, err := ParseURIAt(uriA, now.Add(30*time.Second))
	if err != nil {
		t.Fatal(err)
	}

	// Simulate an already-running remote server whose real Node.ID differs from
	// the placeholder chosen in Node A's wizard.
	var kharejCfg config.Config
	kharejCfg.Node.ID = "kharej-prod-01"
	kharejCfg.Node.Role = "hybrid"
	kharejCfg.Node.IdentityKeyFile = "/etc/marmot/kharej.key"
	kharejCfg.ApplyDefaults()

	if err := ApplyEnvelope(&kharejCfg, envA); err != nil {
		t.Fatal(err)
	}
	if kharejCfg.Node.ID != "kharej-prod-01" {
		t.Fatalf("ApplyEnvelope mutated running node ID to %q", kharejCfg.Node.ID)
	}
	if errs := kharejCfg.Validate(); countErrors(errs) > 0 {
		t.Fatalf("kharej config invalid: %v", errs)
	}
	if kharejCfg.Peers[0].PublicKey != config.FormatPublicKey(iranID.PublicKey()) {
		t.Fatalf("kharej did not pin iran's real public key: %q", kharejCfg.Peers[0].PublicKey)
	}

	// Export return link from Node B and apply on Node A.
	uriB, err := ExportPeerLinkAt(&kharejCfg, kharejID.PublicKey(), kharejID.Sign, "iran-edge-01", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	assertNoSeedInURI(t, uriB)

	envB, err := ParseURIAt(uriB, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyEnvelope(&iranCfg, envB); err != nil {
		t.Fatal(err)
	}
	if errs := iranCfg.Validate(); countErrors(errs) > 0 {
		t.Fatalf("iran finalized config invalid: %v", errs)
	}
	if iranCfg.Peers[0].ID != "kharej-prod-01" {
		t.Fatalf("expected pending peer renamed to kharej-prod-01, got %q", iranCfg.Peers[0].ID)
	}
	if iranCfg.Peers[0].PublicKey != config.FormatPublicKey(kharejID.PublicKey()) {
		t.Fatalf("iran did not pin kharej's real public key: %q", iranCfg.Peers[0].PublicKey)
	}
	if got := iranCfg.Steering.PortPeers["443"]; len(got) != 1 || got[0] != "kharej-prod-01" {
		t.Fatalf("steering port_peers not updated after rename: %+v", iranCfg.Steering.PortPeers)
	}

	// End-to-end verification: establish a real Noise IK v2 session over Masked UDP
	// between the two resulting configurations.
	verifyRealNoiseSession(t, &iranCfg, iranID, &kharejCfg, kharejID)
}

func verifyRealNoiseSession(t *testing.T, iranCfg *config.Config, iranID *crypto.Identity, kharejCfg *config.Config, kharejID *crypto.Identity) {
	t.Helper()
	var udpListen *config.TransportListen
	for i := range iranCfg.TransportListen {
		if iranCfg.TransportListen[i].Transport == "udp" {
			udpListen = &iranCfg.TransportListen[i]
			break
		}
	}
	if udpListen == nil {
		t.Fatal("missing udp listener on iran config")
	}

	tr, err := transport.Get("udp")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tr.Listen(context.Background(), transport.ListenConfig{
		Addr:    netip.MustParseAddrPort("127.0.0.1:0"),
		Options: udpListen.Options,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	iranPeerPub, err := config.ParsePublicKey(iranCfg.Peers[0].PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := session.NewPeerKeys(map[core.NodeID]ed25519.PublicKey{
		core.NodeID(iranCfg.Peers[0].ID): iranPeerPub,
	})
	if err != nil {
		t.Fatal(err)
	}

	accepted := make(chan session.PeerSession, 1)
	connCfg := session.ConnConfig{
		SendBuffer:    1 << 20,
		ProbeInterval: time.Second,
		DeadAfter:     4 * time.Second,
		ResumeTimeout: 5 * time.Second,
	}
	acc, err := session.NewAcceptor(session.AcceptorConfig{
		Local:     iranID,
		Peers:     keys,
		Caps:      crypto.CapMultipath | crypto.CapDatagrams | crypto.CapUDP,
		Conn:      connCfg,
		OnSession: func(s session.PeerSession) { accepted <- s },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = acc.Close() }()

	go func() {
		c, err := ln.Accept()
		if err == nil {
			_ = acc.Handle(context.Background(), c, session.PathMeta{Transport: "udp"})
		}
	}()

	var udpEp *config.Endpoint
	for i := range kharejCfg.Peers[0].Endpoints {
		if kharejCfg.Peers[0].Endpoints[i].Transport == "udp" {
			udpEp = &kharejCfg.Peers[0].Endpoints[i]
			break
		}
	}
	if udpEp == nil {
		t.Fatal("missing outbound udp endpoint on kharej config")
	}

	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rawConn, err := tr.Dial(ctx, transport.Endpoint{
		Addr:    netip.MustParseAddrPort(fmt.Sprintf("127.0.0.1:%s", portStr)),
		Options: udpEp.Options,
	}, netip.Addr{})
	if err != nil {
		t.Fatalf("udp dial: %v", err)
	}
	kharejPeerPub, err := config.ParsePublicKey(kharejCfg.Peers[0].PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	sessA, err := session.Dial(ctx, session.DialConfig{
		Local:   kharejID,
		LocalID: core.NodeID(kharejCfg.Node.ID),
		Peer:    core.NodeID(kharejCfg.Peers[0].ID),
		PeerKey: kharejPeerPub,
		Caps:    crypto.CapMultipath | crypto.CapDatagrams | crypto.CapUDP,
		Conn:    connCfg,
	}, rawConn, session.PathMeta{Transport: "udp", Remote: ln.Addr().String()})
	if err != nil {
		t.Fatalf("Noise IK session.Dial failed between paired configs: %v", err)
	}
	defer func() { _ = sessA.Close() }()

	select {
	case sessB := <-accepted:
		_ = sessB.Close()
	case <-ctx.Done():
		t.Fatal("timed out waiting for inbound Noise IK session")
	}
}

func TestLinkExpiryAndClockSkew(t *testing.T) {
	id, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	var cfg config.Config
	cfg.Node.ID = "node-a"
	cfg.Node.IdentityKeyFile = "a.key"
	cfg.ApplyDefaults()

	t0 := time.Unix(1_700_000_000, 0)
	uri, err := BuildTunnelAt(&cfg, id.PublicKey(), id.Sign, TunnelSpec{
		Name:       "node-b",
		Topology:   "bidir",
		Preset:     "allweather",
		PublicHost: "198.51.100.5",
	}, t0)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := ParseURIAt(uri, t0.Add(5*time.Minute)); err != nil {
		t.Fatalf("fresh link rejected: %v", err)
	}
	if _, err := ParseURIAt(uri, t0.Add(LinkTTL+time.Second)); !errors.Is(err, ErrInvalidLink) {
		t.Fatalf("expired link accepted: err=%v", err)
	}
	if _, err := ParseURIAt(uri, t0.Add(-maxClockSkew-time.Second)); !errors.Is(err, ErrInvalidLink) {
		t.Fatalf("future-skewed link accepted: err=%v", err)
	}
}

func TestMultiplePendingSlotsTargetValidationAndDuplicateIDGuard(t *testing.T) {
	now := time.Now()
	iranID, _ := crypto.GenerateIdentity()
	deID, _ := crypto.GenerateIdentity()
	nlID, _ := crypto.GenerateIdentity()

	var iranCfg config.Config
	iranCfg.Node.ID = "iran-hub"
	iranCfg.Node.IdentityKeyFile = "iran.key"
	iranCfg.ApplyDefaults()

	// Create two concurrent pending tunnel slots on iran-hub.
	uriDE, err := BuildTunnelAt(&iranCfg, iranID.PublicKey(), iranID.Sign, TunnelSpec{
		Name: "slot-de", Topology: "reverse", Preset: "allweather", PublicHost: "198.51.100.1",
		Ports: []PortMapping{{Port: 443, TargetPort: 443}},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	uriNL, err := BuildTunnelAt(&iranCfg, iranID.PublicKey(), iranID.Sign, TunnelSpec{
		Name: "slot-nl", Topology: "reverse", Preset: "allweather", PublicHost: "198.51.100.1",
		Ports: []PortMapping{{Port: 8443, TargetPort: 8443}},
	}, now)
	if err != nil {
		t.Fatal(err)
	}

	envDE, _ := ParseURIAt(uriDE, now)
	envNL, _ := ParseURIAt(uriNL, now)

	// Remote node 1 ("fra-real-01") joins uriDE; remote node 2 ("ams-real-02") joins uriNL.
	var deCfg, nlCfg config.Config
	deCfg.Node.ID = "fra-real-01"
	deCfg.Node.IdentityKeyFile = "de.key"
	deCfg.ApplyDefaults()
	if err := ApplyEnvelope(&deCfg, envDE); err != nil {
		t.Fatal(err)
	}
	replyDE, err := ExportReplyLinkAt(&deCfg, deID.PublicKey(), deID.Sign, envDE, now)
	if err != nil {
		t.Fatal(err)
	}

	nlCfg.Node.ID = "ams-real-02"
	nlCfg.Node.IdentityKeyFile = "nl.key"
	nlCfg.ApplyDefaults()
	if err := ApplyEnvelope(&nlCfg, envNL); err != nil {
		t.Fatal(err)
	}
	replyNL, err := ExportReplyLinkAt(&nlCfg, nlID.PublicKey(), nlID.Sign, envNL, now)
	if err != nil {
		t.Fatal(err)
	}

	// Wrong-target guard: applying replyNL on a third node ("other-iran") must fail.
	var otherCfg config.Config
	otherCfg.Node.ID = "other-iran"
	otherCfg.Node.IdentityKeyFile = "other.key"
	otherCfg.Peers = []config.Peer{{ID: "slot-nl", PublicKey: config.PendingPublicKey, Weight: 5}}
	otherCfg.ApplyDefaults()
	replyEnvNL, _ := ParseURIAt(replyNL, now)
	if err := ApplyEnvelope(&otherCfg, replyEnvNL); err == nil {
		t.Fatal("expected return link addressed to iran-hub to be rejected on other-iran")
	}

	// Apply replies out of order on iran-hub: each must bind its exact SlotID without creating extra peers.
	if err := ApplyEnvelope(&iranCfg, replyEnvNL); err != nil {
		t.Fatalf("apply replyNL: %v", err)
	}
	replyEnvDE, _ := ParseURIAt(replyDE, now)
	if err := ApplyEnvelope(&iranCfg, replyEnvDE); err != nil {
		t.Fatalf("apply replyDE: %v", err)
	}
	if len(iranCfg.Peers) != 2 {
		t.Fatalf("expected 2 peers, got %d: %+v", len(iranCfg.Peers), iranCfg.Peers)
	}
	if iranCfg.Peers[0].ID != "fra-real-01" || iranCfg.Peers[1].ID != "ams-real-02" {
		t.Fatalf("unexpected bound peer IDs: %+v", iranCfg.Peers)
	}
	if got := iranCfg.Steering.PortPeers["8443"]; len(got) != 1 || got[0] != "ams-real-02" {
		t.Fatalf("port 8443 steering not updated to ams-real-02: %+v", iranCfg.Steering.PortPeers)
	}

	// Duplicate-ID guard: if a new pending slot "slot-dup" receives a reply from an already-bound ID ("fra-real-01"), reject!
	uriDup, err := BuildTunnelAt(&iranCfg, iranID.PublicKey(), iranID.Sign, TunnelSpec{
		Name: "slot-dup", Topology: "reverse", Preset: "allweather", PublicHost: "198.51.100.1",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	envDup, _ := ParseURIAt(uriDup, now)
	replyDup, _ := ExportReplyLinkAt(&deCfg, deID.PublicKey(), deID.Sign, envDup, now)
	replyEnvDup, _ := ParseURIAt(replyDup, now)
	if err := ApplyEnvelope(&iranCfg, replyEnvDup); err == nil {
		t.Fatal("expected duplicate peer ID rename to be rejected")
	}
}

func countErrors(issues []config.Issue) int {
	n := 0
	for _, is := range issues {
		if is.Severity == config.SeverityError {
			n++
		}
	}
	return n
}

func TestCarrierModesAndLocalCertificates(t *testing.T) {
	cfg := &config.Config{}
	modes := []string{"kcp", "kcp-fec", "ws", "ws-plain", "quic", "quicv2"}
	for _, l := range udp.Looks() {
		modes = append(modes, "udp-"+l)
	}
	for _, name := range transport.Names() {
		if strings.HasPrefix(name, "raw-") {
			modes = append(modes, name)
		}
	}
	for range 2 {
		ls := ensureListeners(cfg, modes, "", collectUsedPorts(cfg, nil))
		if len(cfg.TransportListen) != len(modes) {
			t.Fatal("duplicate listeners")
		}
		seen := map[uint16]bool{}
		for i, ep := range endpointsFromListeners(ls, "both") {
			if listenerMode(ep.Transport, ep.Options) != modes[i] || seen[ls[i].Port] {
				t.Fatalf("bad mode %d: %+v", i, ep)
			}
			seen[ls[i].Port] = true
		}
	}
	if !slices.Equal(udp.Looks(), config.UDPLooks) {
		t.Fatalf("validation knows %v, the transport %v", config.UDPLooks, udp.Looks())
	}
	opts := map[string]any{"cert_file": "local", "key_file": "private", "ca_pem": "trust", "path": "/m"}
	specs := toListenerSpecs([]config.TransportListen{{Transport: "https", Options: opts}})
	if len(specs[0].Options) != 1 || specs[0].Options["path"] != "/m" || len(opts) != 4 {
		t.Fatal("certificate settings crossed pairing boundary")
	}
	for _, mode := range []string{"https", "http2", "masque", "typo"} {
		if _, err := BuildTunnel(cfg, nil, nil, TunnelSpec{Name: "remote", Preset: "custom", Carriers: []string{mode}}); err == nil {
			t.Fatal(mode)
		}
	}
}
