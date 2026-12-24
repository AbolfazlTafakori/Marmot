package native

import (
	"bufio"
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"

	"marmot/internal/serviceprofile"
)

// TestVPNPairs joins two processes in network namespaces of their own with
// each WireGuard mode. It needs CAP_SYS_ADMIN.
func TestVPNPairs(t *testing.T) {
	if os.Getenv("MARMOT_TEST_NETNS") != "1" {
		t.Skip("set MARMOT_TEST_NETNS=1 with CAP_SYS_ADMIN")
	}
	t.Chdir(t.TempDir())
	t.Setenv("MARMOT_FLEET_PROFILES", "1") // keys come from ./fleet
	for _, tc := range []struct{ name, mode, word string }{{"wireguard", "wireguard", ""}, {"awg", "awg", ""}, {"awg-hidden", "awg", "some word"}} {
		t.Run(tc.name, func(t *testing.T) { vpnPair(t, tc.mode, tc.word) })
	}
}

func vpnPair(t *testing.T, mode, word string) {
	var keys [2]*ecdh.PrivateKey
	for i := range keys {
		k, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		keys[i] = k
	}
	units := [2]string{"marmot-awg@a", "marmot-awg@b"}
	for i, unit := range units {
		dir := filepath.Clean(serviceprofile.Credentials(unit))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for file, key := range map[string][]byte{"private.key": keys[i].Bytes(), "peer.pub": keys[1-i].PublicKey().Bytes()} {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(base64.StdEncoding.EncodeToString(key)), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	client := serviceprofile.Profile{Mode: mode, Role: "client", Device: "mtw", Addr: "192.0.2.2:5100", Local: "10.9.0.1", Peer: "10.9.0.2", MTU: 1400, Obfuscation: word}
	server := client
	server.Role, server.Addr, server.Local, server.Peer = "server", "0.0.0.0:5100", client.Peer, client.Local
	attrs := netlink.NewLinkAttrs()
	attrs.Name = "v0"
	if err := netlink.LinkAdd(&netlink.Veth{LinkAttrs: attrs, PeerName: "v1"}); err != nil {
		t.Fatal(err)
	}
	var stop [2]func() error
	for i, p := range []serviceprofile.Profile{server, client} {
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestVPNSide$", "-test.v") //nolint:gosec // this test binary
		cmd.Env = append(os.Environ(), "MARMOT_VPN_SIDE="+string(raw), "MARMOT_VPN_UNIT="+units[1-i], fmt.Sprintf("MARMOT_VPN_DEVICE=v%d", 1-i))
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: unix.CLONE_NEWNET}
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		dev, err := netlink.LinkByName(fmt.Sprintf("v%d", 1-i))
		if err == nil {
			err = netlink.LinkSetNsPid(dev, cmd.Process.Pid)
		}
		if err != nil {
			t.Fatal(err)
		}
		_, _ = stdin.Write([]byte("go\n"))
		stop[i] = func() error {
			if i == 0 {
				_ = stdin.Close()
			}
			if err := cmd.Wait(); err != nil {
				return fmt.Errorf("%s: %w\n%s", p.Role, err, out.String())
			}
			t.Logf("%s", out.String())
			return nil
		}
	}
	if err := errors.Join(stop[1](), stop[0]()); err != nil {
		t.Fatal(err)
	}
}

// TestVPNSide is one end of a pair, in a process and namespace of its own.
func TestVPNSide(t *testing.T) {
	raw := os.Getenv("MARMOT_VPN_SIDE")
	if raw == "" {
		t.Skip("helper of TestVPNPairs")
	}
	var p serviceprofile.Profile
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	in := bufio.NewReader(os.Stdin)
	if _, err := in.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	outer := "192.0.2.1/24"
	if p.Role == "server" {
		outer = "192.0.2.2/24"
	}
	dev, err := netlink.LinkByName(os.Getenv("MARMOT_VPN_DEVICE"))
	if err != nil {
		t.Fatal(err)
	}
	addr, err := netlink.ParseAddr(outer)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(netlink.AddrAdd(dev, addr), netlink.LinkSetUp(dev)); err != nil {
		t.Fatal(err)
	}
	l, err := OpenVPNLink(os.Getenv("MARMOT_VPN_UNIT"), p)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Logf("%s runs as %T", p.Mode, l)
	far := netip.MustParseAddrPort("10.9.0.2:5000")
	if p.Role == "server" {
		pc, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(far))
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			buf := make([]byte, 2000)
			for {
				n, from, err := pc.ReadFromUDPAddrPort(buf)
				if err != nil {
					return
				}
				_, _ = pc.WriteToUDPAddrPort(buf[:n], from)
			}
		}()
		_, _ = in.ReadString('\n') // until the client is done
		_ = pc.Close()
		return
	}
	c, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(far))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	msg, buf := make([]byte, 1300), make([]byte, 2000)
	for range 60 {
		_, _ = c.Write(msg)
		_ = c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if n, err := c.Read(buf); err == nil && n == len(msg) {
			return
		}
	}
	t.Fatal("no answer through the link")
}
