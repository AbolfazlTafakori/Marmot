package socks5

import (
	"bufio"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestHTTPConnectModes(t *testing.T) {
	for _, mode := range []string{"http_connect", "mixed"} {
		t.Run(mode, func(t *testing.T) {
			o := &echoOpener{}
			cfg := Config{Mode: mode, Listen: netip.MustParseAddrPort("0.0.0.0:0"), Opener: o, UDPIdleTimeout: time.Second}
			if srv, err := Listen(cfg); err == nil {
				_ = srv.Close()
				t.Fatal("public bind allowed")
			}
			cfg.Listen = netip.MustParseAddrPort("127.0.0.1:0")
			srv, err := Listen(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer srv.Close()
			if mode == "mixed" {
				c, rep, _ := dial(t, srv, cmdConnect, Addr{Host: "example.org", Port: 443})
				_ = c.Close()
				if rep != RepSucceeded {
					t.Fatal(rep)
				}
			}
			for _, tc := range []struct{ request, status string }{
				{"CONNECT example.org:443 HTTP/1.1", "200"},
				{"CONNECT [::1]:8080 HTTP/1.1", "200"},
				{"CONNECT example.org:9 HTTP/1.1", "502"},
				{"GET / HTTP/1.1", "400"},
				{"CONNECT example.org:0 HTTP/1.1", "400"},
				{"CONNECT user@example.org:443 HTTP/1.1", "400"},
				{"CONNECT example.org:443 HTTP/1.1\r\nTransfer-Encoding: chunked", "400"},
				{"CONNECT example.org:443 HTTP/1.1\r\nX-Long: " + strings.Repeat("a", 17000), "400"},
			} {
				func() {
					c, err := net.DialTimeout("tcp", srv.Addr().String(), time.Second)
					if err != nil {
						t.Fatal(err)
					}
					defer c.Close()
					_ = c.SetDeadline(time.Now().Add(3 * time.Second))
					_, err = io.WriteString(c, tc.request+"\r\nHost: example.org:443\r\n\r\npayload")
					if err != nil {
						t.Fatal(err)
					}
					br := bufio.NewReader(c)
					line, err := br.ReadString('\n')
					if err != nil || !strings.HasPrefix(line, "HTTP/1.1 "+tc.status+" ") {
						t.Fatalf("want %s, got %q %v", tc.status, line, err)
					}
					if tc.status == "200" {
						b := make([]byte, 9)
						if _, err = io.ReadFull(br, b); err != nil || string(b) != "\r\npayload" {
							t.Fatalf("lost buffered bytes %q %v", b, err)
						}
					}
				}()
			}
			o.mu.Lock()
			defer o.mu.Unlock()
			want := 3
			if mode == "mixed" {
				want++
			}
			if o.conns != want {
				t.Fatalf("unexpected opens: %v", o.dsts)
			}
		})
	}
}

func TestConnectRejectFinBeforeDrain(t *testing.T) {
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	peer, err := ln.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); defer peer.Close(); rejectConnect(peer, "400 Bad Request") }()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	b, err := io.ReadAll(c)
	if err != nil || !strings.HasPrefix(string(b), "HTTP/1.1 400 ") || !strings.Contains(string(b), "Content-Length: 0") {
		t.Fatalf("missing rejection: %q %v", b, err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("unbounded drain")
	}
}
