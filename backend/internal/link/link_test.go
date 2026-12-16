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
	"strings"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/session"
	"marmot/internal/transport"
	_ "marmot/internal/transport/tls"
	_ "marmot/internal/transport/udp"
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

func countErrors(issues []config.Issue) int {
	n := 0
	for _, is := range issues {
		if is.Severity == config.SeverityError {
			n++
		}
	}
	return n
}
