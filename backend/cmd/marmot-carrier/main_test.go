package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"marmot/internal/testcert"
	"marmot/internal/transport"
	"marmot/internal/transport/tcp"
)

func client() profile {
	return profile{Mode: "xhttp", Role: "client", Listen: netip.MustParseAddrPort("127.0.0.1:19000"), Remote: netip.MustParseAddrPort("192.0.2.1:443"), ID: "fd54693b-b5a3-4ba1-813e-17664205d950", Path: "/marmot", ServerName: "example.com"}
}
func TestCarrierValidation(t *testing.T) {
	for _, change := range []func(*profile){
		func(p *profile) { p.Listen = netip.MustParseAddrPort("0.0.0.0:9000") },
		func(p *profile) { p.ID = "wrong" },
		func(p *profile) { p.CAFile = "missing" },
		func(p *profile) { p.Mode = "invalid" },
		func(p *profile) { p.Path = "/" },
		func(p *profile) { p.Path = "/a?b" },
		func(p *profile) { p.Role = "server" },
		func(p *profile) { p.Source = netip.IPv6Loopback() },
	} {
		p := client()
		change(&p)
		if _, _, err := p.compile("test"); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
	p := client()
	two := p
	two.Listen = netip.MustParseAddrPort("127.0.0.1:19001")
	for _, profiles := range [][]profile{{p, p}, {p, two}} {
		b, _ := json.Marshal(profiles)
		var out bytes.Buffer
		err := render(bytes.NewReader(b), &out)
		if profiles[0] == profiles[1] {
			if err == nil || out.Len() != 0 {
				t.Fatal("duplicate listener")
			}
		} else if err != nil || !bytes.Contains(out.Bytes(), []byte("stream-up")) || !bytes.Contains(out.Bytes(), []byte("blackhole")) || bytes.Contains(out.Bytes(), []byte("allowInsecure")) {
			t.Fatal("unsafe or missing settings", err)
		}
	}
}
func TestVisionTLS(t *testing.T) {
	p := client()
	p.Mode = "vision"
	if _, _, err := p.compile("test"); err == nil {
		t.Fatal("ambiguous vision path")
	}
	p.Path = ""
	_, o, err := p.compile("test")
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(o)
	if err != nil || !bytes.Contains(b, []byte("xtls-rprx-vision")) || !bytes.Contains(b, []byte(`"security":"tls"`)) || bytes.Contains(b, []byte("xhttp")) {
		t.Fatal("invalid Vision flow")
	}
}

func TestCarrierWire(t *testing.T) {
	bin := os.Getenv("MARMOT_TEST_XRAY")
	if bin == "" {
		t.Skip("set MARMOT_TEST_XRAY to an approved Xray executable")
	}
	for _, mode := range []string{"xhttp", "vision"} {
		t.Run(mode, func(t *testing.T) { exercise(t, mode, bin) })
	}
}
func exercise(t *testing.T, mode, bin string) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	l, err := (tcp.Transport{}).Listen(ctx, transport.ListenConfig{Addr: netip.MustParseAddrPort("[::]:0"), Options: map[string]any{"loopback_only": true}})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	local := netip.MustParseAddrPort(l.Addr().String())
	if !local.Addr().IsLoopback() {
		t.Fatal("exposed listener")
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	reserve := func() netip.AddrPort {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		return netip.MustParseAddrPort(ln.Addr().String())
	}
	opts, _ := testcert.Loopback(t)
	c := client()
	c.Mode = mode
	if mode == "vision" {
		c.Path = ""
	}
	c.Listen = reserve()
	c.Remote = reserve()
	c.CAFile = opts["cert_file"].(string)
	s := profile{Role: "server", Mode: mode, Listen: c.Remote, Local: local, ID: c.ID, ServerName: c.ServerName, Path: c.Path, CertFile: c.CAFile, KeyFile: opts["key_file"].(string)}
	bad := c
	bad.Listen = reserve()
	bad.ID = "2093593f-dafc-47ca-99e9-95edc6762a36"
	b, _ := json.Marshal([]profile{s, c, bad})
	var log bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- manage(ctx, bin, bytes.NewReader(b), &log) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		if strings.Count(log.String(), "state=started") != 3 || strings.Count(log.String(), "state=stopped") != 3 || strings.Contains(log.String(), c.ID) {
			t.Error("unexpected helper lifecycle", log.String())
		}
	}()
	dial := func(addr netip.AddrPort) net.Conn {
		t.Helper()
		var d net.Dialer
		for ctx.Err() == nil {
			conn, err := d.DialContext(ctx, "tcp", addr.String())
			if err == nil {
				return conn
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatal(ctx.Err())
		return nil
	}
	_ = dial(c.Remote).Close()
	conn := dial(c.Listen)
	defer conn.Close()
	unauthorized := dial(bad.Listen)
	defer unauthorized.Close()
	_ = unauthorized.SetDeadline(time.Now().Add(4 * time.Second))
	if _, err = unauthorized.Write([]byte("reject")); err != nil {
		t.Fatal(err)
	}
	if n, err := unauthorized.Read(make([]byte, 6)); n != 0 || err == nil || os.IsTimeout(err) {
		t.Fatalf("expected rejection, received %d bytes: %v", n, err)
	}

	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	for _, size := range []int{32, 65536, 262144} {
		data := bytes.Repeat([]byte{7}, size)
		if _, err = conn.Write(data); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(data))
		if _, err = io.ReadFull(conn, got); err != nil || !bytes.Equal(got, data) {
			t.Fatal(size, err)
		}
	}
}

func TestSupervisor(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	calls := 0
	var events []string
	supervise(ctx, func() error {
		calls++
		if calls == 3 {
			cancel()
		}
		return io.EOF
	}, func(s string) { events = append(events, s) }, time.Millisecond)
	if calls != 3 || strings.Join(events, ",") != "failed,failed,stopped" {
		t.Fatal(calls, events)
	}
	if dispatch([]string{"run", "relative"}, strings.NewReader("[]"), io.Discard) == nil {
		t.Fatal("relative executable accepted")
	}
	p := client()
	other := p
	other.Listen = netip.MustParseAddrPort("0.0.0.0:19000")
	b, _ := json.Marshal([]profile{p, other})
	if _, err := decode(bytes.NewReader(b)); err == nil {
		t.Fatal("wildcard collision")
	}
}
