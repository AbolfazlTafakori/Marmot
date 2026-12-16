package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/doctor"
	"marmot/internal/session"
	"marmot/internal/transport"
)

func TestCmdDoctorJSON(t *testing.T) {
	dir := t.TempDir()
	clientID, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	serverID, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "identity.key")
	if err := clientID.SaveIdentity(keyPath); err != nil {
		t.Fatal(err)
	}

	peers, err := session.NewPeerKeys(map[core.NodeID]ed25519.PublicKey{
		"iran-01": clientID.PublicKey(),
	})
	if err != nil {
		t.Fatal(err)
	}
	acc, err := session.NewAcceptor(session.AcceptorConfig{
		Local: serverID,
		Peers: peers,
		Caps:  crypto.CapUDP | crypto.CapMultipath | crypto.CapDatagrams,
		Conn: session.ConnConfig{
			SendBuffer:    65536,
			ProbeInterval: 50 * time.Millisecond,
			DeadAfter:     2 * time.Second,
			ResumeTimeout: 5 * time.Second,
		},
		OnSession: func(s session.PeerSession) {
			go func() {
				<-s.Done()
				_ = s.Close()
			}()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = acc.Close() })

	tr, _ := transport.Get("tcp")
	l, err := tr.Listen(context.Background(), transport.ListenConfig{Addr: netip.MustParseAddrPort("127.0.0.1:0")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				_ = acc.Handle(context.Background(), c, session.PathMeta{
					Transport: "tcp",
					Local:     c.LocalAddr().String(),
					Remote:    c.RemoteAddr().String(),
				})
			}()
		}
	}()

	port := netip.MustParseAddrPort(l.Addr().String()).Port()
	cfgPath := filepath.Join(dir, "marmot.toml")
	cfg := "[node]\nid = \"iran-01\"\nrole = \"relay\"\nidentity_key_file = " + quoteTOML(keyPath) + "\n" +
		"[[peers]]\nid = \"kharej-01\"\npublic_key = " + quoteTOML(config.FormatPublicKey(serverID.PublicKey())) + "\n" +
		"ipv4_pool = [\"127.0.0.1\"]\n" +
		"[[peers.endpoints]]\ntransport = \"tcp\"\nports = [" + itoa(port) + "]\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := dispatch([]string{"doctor", "-config", cfgPath, "-probe", "150ms", "-json"}, &out); err != nil {
		t.Fatalf("doctor failed: %v", err)
	}
	var report struct {
		Results []doctor.Result `json:"results"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("unmarshal json: %v\n%s", err, out.String())
	}
	if len(report.Results) != 1 || !report.Results[0].OK {
		t.Fatalf("unexpected doctor results: %+v", report.Results)
	}
}

func quoteTOML(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func itoa(v uint16) string {
	b := make([]byte, 0, 5)
	if v == 0 {
		return "0"
	}
	var tmp [5]byte
	i := len(tmp)
	for v > 0 {
		i--
		tmp[i] = byte('0' + v%10)
		v /= 10
	}
	b = append(b, tmp[i:]...)
	return string(b)
}
