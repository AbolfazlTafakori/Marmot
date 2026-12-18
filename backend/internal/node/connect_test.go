package node

import (
	"fmt"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
)

func TestHTTPConnectExit(t *testing.T) {
	entryID, _ := crypto.GenerateIdentity()
	exitID, _ := crypto.GenerateIdentity()
	inter, local := freePort(t), freePort(t)
	const service = `
[[tunnels]]
id="proxy-test"
mode="exit"
[[tunnels.members]]
peer_id=%q
role=%q
[[tunnels.services]]
id="local"
kind=%q
bind="127.0.0.1"
port=%d
`
	exitCfg := fmt.Sprintf(`schema_version=2
[node]
id="remote"
role="exit"
identity_key_file="unused"
[[transport_listen]]
transport="tcp"
port=%d
[[peers]]
id="local"
public_key=%q
`, inter, config.FormatPublicKey(entryID.PublicKey())) + fmt.Sprintf(service, "local", "entry", "http_connect", freePort(t))
	entryCfg := fmt.Sprintf(`schema_version=2
[node]
id="local"
role="hybrid"
identity_key_file="unused"
[session]
version=2
probe_interval="200ms"
[[peers]]
id="remote"
public_key=%q
ipv4_pool=["127.0.0.1"]
[[peers.endpoints]]
transport="tcp"
ports=[%d]
`, config.FormatPublicKey(exitID.PublicKey()), inter) + fmt.Sprintf(service, "remote", "exit", "mixed", local)
	exit, err := New(parse(t, exitCfg), exitID, Options{exitDestinations: func(ip netip.Addr) bool { return ip.IsLoopback() }})
	if err != nil {
		t.Fatal(err)
	}
	if err = exit.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exit.Stop() })
	entry := startTestNode(t, entryCfg, entryID)
	waitTunnelsReady(t, entry, []string{"proxy-test"}, 10*time.Second)
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", local), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	target := fmt.Sprintf("127.0.0.1:%d", echoServer(t))
	if _, err = fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\nhello", target, target); err != nil {
		t.Fatal(err)
	}
	const want = "HTTP/1.1 200 Connection Established\r\n\r\nhello"
	b := make([]byte, len(want))
	if _, err = io.ReadFull(c, b); err != nil || string(b) != want {
		t.Fatalf("%q %v", b, err)
	}
}
