package config

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/BurntSushi/toml"
)

func testPubKey(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return FormatPublicKey(pub)
}

func TestPhase03LegacyMigrationRoundTripAndIdempotency(t *testing.T) {
	pk1 := testPubKey(t)
	pk2 := testPubKey(t)

	legacyTOML := fmt.Sprintf(`
[node]
id = "iran-legacy-01"
role = "hybrid"
identity_key_file = "/etc/marmot/id.key"

[steering]
tunneled_ports = [443, 8443]
vip_control_ports = [2053]
protocols = ["tcp", "udp"]
[steering.port_map]
8443 = 18443
[steering.port_protocols]
2053 = ["tcp"]
[steering.port_peers]
"8443" = ["kharej-2"]
[steering.port_quota]
443 = "50GiB"
[steering.port_rate_bps]
443 = "10MiB"

[socks5]
enabled = true
listen = "127.0.0.1:1080"
split_dns_listen = "127.0.0.1:5353"

[[peers]]
id = "kharej-1"
public_key = %q
weight = 5
ipv4_pool = ["198.51.100.1"]
  [[peers.endpoints]]
  transport = "tls"
  ports = [9443]

[[peers]]
id = "kharej-2"
public_key = %q
weight = 2
ipv4_pool = ["198.51.100.2"]
  [[peers.endpoints]]
  transport = "tls"
  ports = [9443]
`, pk1, pk2)

	loaded, err := Parse([]byte(legacyTOML))
	if err != nil {
		t.Fatalf("parse legacy v1 failed: %v", err)
	}
	if loaded.Config.SchemaVersion != 1 {
		t.Fatalf("expected schema_version 1, got %d", loaded.Config.SchemaVersion)
	}

	res1, err := MigrateV1ToV2(loaded.Config)
	if err != nil {
		t.Fatalf("MigrateV1ToV2 failed: %v", err)
	}
	if !res1.Changed || res1.Config.SchemaVersion != 2 {
		t.Fatalf("expected changed v2 config, got changed=%v ver=%d", res1.Changed, res1.Config.SchemaVersion)
	}
	// Expect 2 relay tunnels (ports 443+2053 -> [kharej-1,kharej-2], port 8443 -> [kharej-2]) + 1 exit tunnel.
	if len(res1.Config.Tunnels) != 3 {
		t.Fatalf("expected 3 migrated tunnels, got %d: %+v", len(res1.Config.Tunnels), res1.Config.Tunnels)
	}
	if len(res1.Warnings) == 0 {
		t.Fatal("expected migration preview warnings for implicit empty port_peers expansion")
	}

	// Marshal to TOML and re-parse strictly!
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(res1.Config); err != nil {
		t.Fatalf("encode migrated v2 TOML: %v", err)
	}
	reloaded, err := Parse(buf.Bytes())
	if err != nil {
		t.Fatalf("re-parse migrated v2 TOML failed: %v\n%s", err, buf.String())
	}
	if len(reloaded.Config.Tunnels) != 3 {
		t.Fatalf("reloaded tunnel count=%d want 3", len(reloaded.Config.Tunnels))
	}

	// Verify effective port_map, quota, rate_bps, class, and members survived round-trip.
	var found8443, found443, foundExit bool
	for _, tun := range reloaded.Config.Tunnels {
		for _, sv := range tun.Services {
			switch sv.Port {
			case 8443:
				found8443 = true
				if sv.TargetPort != 18443 || len(tun.Members) != 1 || tun.Members[0].PeerID != "kharej-2" {
					t.Fatalf("port 8443 mapping/members drifted: sv=%+v members=%+v", sv, tun.Members)
				}
			case 443:
				found443 = true
				if sv.Quota != 50<<30 || sv.RateBps != 10<<20 {
					t.Fatalf("port 443 limits drifted: quota=%d rate=%d", sv.Quota, sv.RateBps)
				}
			case 1080:
				foundExit = true
				if sv.Kind != "socks5" || sv.Bind != "127.0.0.1" {
					t.Fatalf("socks5 service drifted: %+v", sv)
				}
			}
		}
	}
	if !found8443 || !found443 || !foundExit {
		t.Fatalf("missing migrated services: 8443=%v 443=%v exit=%v", found8443, found443, foundExit)
	}

	// Idempotency: migrating an already-v2 config must be a no-op with zero new tunnels.
	res2, err := MigrateV1ToV2(reloaded.Config)
	if err != nil {
		t.Fatalf("second MigrateV1ToV2 failed: %v", err)
	}
	if res2.Changed {
		t.Fatal("second MigrateV1ToV2 must report Changed=false")
	}
	if len(res2.Config.Tunnels) != len(reloaded.Config.Tunnels) {
		t.Fatalf("second migration changed tunnel count: %d -> %d", len(reloaded.Config.Tunnels), len(res2.Config.Tunnels))
	}
}

func TestPhase03ValidationRejectsConflictsEmptyMembersAndBrokenRefs(t *testing.T) {
	pk1 := testPubKey(t)
	baseHeader := fmt.Sprintf(`
schema_version = 2
[node]
id = "val-node"
identity_key_file = "/etc/marmot/id.key"
[[transport_listen]]
transport = "tls"
port = 9443
[[peers]]
id = "peer-1"
public_key = %q
ipv4_pool = ["198.51.100.1"]
  [[peers.endpoints]]
  transport = "tls"
  ports = [9443]
`, pk1)

	cases := []struct {
		name string
		body string
	}{
		{
			name: "empty_members_on_enabled_tunnel",
			body: `
[[tunnels]]
id = "tun-a"
  [[tunnels.services]]
  id = "s1"
  port = 443
`,
		},
		{
			name: "duplicate_tunnel_id",
			body: `
[[tunnels]]
id = "tun-dup"
  [[tunnels.members]]
  peer_id = "peer-1"
  [[tunnels.services]]
  id = "s1"
  port = 443
[[tunnels]]
id = "tun-dup"
  [[tunnels.members]]
  peer_id = "peer-1"
  [[tunnels.services]]
  id = "s2"
  port = 8443
`,
		},
		{
			name: "unknown_peer_reference",
			body: `
[[tunnels]]
id = "tun-bad-peer"
  [[tunnels.members]]
  peer_id = "does-not-exist"
  [[tunnels.services]]
  id = "s1"
  port = 443
`,
		},
		{
			name: "wildcard_vs_specific_bind_conflict",
			body: `
[[tunnels]]
id = "tun-a"
  [[tunnels.members]]
  peer_id = "peer-1"
  [[tunnels.services]]
  id = "s1"
  bind = ""
  port = 443
  protocols = ["tcp"]
[[tunnels]]
id = "tun-b"
  [[tunnels.members]]
  peer_id = "peer-1"
  [[tunnels.services]]
  id = "s2"
  bind = "127.0.0.1"
  port = 443
  protocols = ["tcp"]
`,
		},
		{
			name: "protected_ssh_port",
			body: `
[[tunnels]]
id = "tun-ssh"
  [[tunnels.members]]
  peer_id = "peer-1"
  [[tunnels.services]]
  id = "s1"
  port = 22
`,
		},
		{
			name: "transport_listen_collision",
			body: `
[[tunnels]]
id = "tun-collide-tl"
  [[tunnels.members]]
  peer_id = "peer-1"
  [[tunnels.services]]
  id = "s1"
  port = 9443
  protocols = ["tcp"]
`,
		},
		{
			name: "api_port_collision",
			body: `
[[tunnels]]
id = "tun-collide-api"
  [[tunnels.members]]
  peer_id = "peer-1"
  [[tunnels.services]]
  id = "s1"
  port = 7443
  protocols = ["tcp"]
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse([]byte(baseHeader + tc.body)); err == nil {
				t.Fatalf("expected validation error for %s, got nil", tc.name)
			}
		})
	}

	// Positive check: TCP and UDP on the SAME port across two services MUST be allowed.
	samePortDiffProto := baseHeader + `
[[tunnels]]
id = "tun-tcp-udp"
  [[tunnels.members]]
  peer_id = "peer-1"
  [[tunnels.services]]
  id = "s-tcp"
  port = 443
  protocols = ["tcp"]
  [[tunnels.services]]
  id = "s-udp"
  port = 443
  protocols = ["udp"]
`
	if _, err := Parse([]byte(samePortDiffProto)); err != nil {
		t.Fatalf("TCP + UDP on same port should be valid, got: %v", err)
	}
}

func TestPhase03SafeDowngradeAndRuntimeGuard(t *testing.T) {
	pk1 := testPubKey(t)
	singleV2 := fmt.Sprintf(`
schema_version = 2
[node]
id = "dg-node"
identity_key_file = "/etc/marmot/id.key"
[[peers]]
id = "peer-1"
public_key = %q
ipv4_pool = ["198.51.100.1"]
  [[peers.endpoints]]
  transport = "tls"
  ports = [9443]
[[tunnels]]
id = "tun-1"
  [[tunnels.members]]
  peer_id = "peer-1"
  [[tunnels.services]]
  id = "s1"
  port = 443
  target_port = 10443
  protocols = ["tcp"]
`, pk1)

	l1, err := Parse([]byte(singleV2))
	if err != nil {
		t.Fatalf("parse single v2: %v", err)
	}
	v1, err := DowngradeV2ToV1(l1.Config)
	if err != nil {
		t.Fatalf("safe downgrade of single tunnel failed: %v", err)
	}
	if v1.SchemaVersion != 1 || len(v1.Tunnels) != 0 || !slices.Equal(v1.Steering.TunneledPorts, []uint16{443}) || v1.Steering.PortMap["443"] != 10443 {
		t.Fatalf("unexpected v1 downgrade result: %+v", v1.Steering)
	}

	// Multi-tunnel v2 sharing a peer must be rejected by BOTH DowngradeV2ToV1 and CheckPhase03RuntimeSupport.
	multiV2 := singleV2 + `
[[tunnels]]
id = "tun-2"
  [[tunnels.members]]
  peer_id = "peer-1"
  [[tunnels.services]]
  id = "s2"
  port = 8443
  protocols = ["tcp"]
`
	l2, err := Parse([]byte(multiV2))
	if err != nil {
		t.Fatalf("parse multi v2: %v", err)
	}
	if _, err := DowngradeV2ToV1(l2.Config); !errors.Is(err, ErrUnsafeDowngrade) {
		t.Fatalf("expected ErrUnsafeDowngrade for 2 tunnels, got %v", err)
	}
	if err := CheckPhase03RuntimeSupport(l2.Config); !errors.Is(err, ErrIncompleteMultiTunnelRuntime) {
		t.Fatalf("expected ErrIncompleteMultiTunnelRuntime, got %v", err)
	}
}
