package https

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/testcert"
	"marmot/internal/transport"
)

// TestDomainFronting checks that the "host" option sets the HTTP authority
// (Host header for HTTP/1.1, :authority for HTTP/2) the server observes,
// while the TLS SNI stays the front name. The loopback certificate is valid
// for 127.0.0.1, so the SNI must remain that; only the authority is fronted.
func TestDomainFronting(t *testing.T) {
	for _, tr := range []Transport{{}, {h2: true}} {
		name := "upgrade"
		if tr.h2 {
			name = "h2"
		}
		t.Run(name, func(t *testing.T) {
			opts, cert := testcert.Loopback(t)
			seen := make(chan string, 1)
			onServeAuthority = func(a string) {
				select {
				case seen <- a:
				default:
				}
			}
			t.Cleanup(func() { onServeAuthority = nil })

			l, err := tr.Listen(t.Context(), transport.ListenConfig{
				Addr: netip.MustParseAddrPort("127.0.0.1:0"), Options: opts,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()

			ep := transport.Endpoint{
				Addr:    netip.MustParseAddrPort(l.Addr().String()),
				Options: map[string]any{"ca_pem": string(cert), "host": "covert.internal"},
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			c, err := tr.Dial(ctx, ep, netip.Addr{})
			if err != nil {
				t.Fatal("fronted dial:", err)
			}
			defer c.Close()
			if _, err := l.Accept(); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-seen:
				host, _, _ := splitHostMaybePort(got)
				if host != "covert.internal" {
					t.Fatalf("server saw authority %q, want fronted covert.internal", got)
				}
			case <-ctx.Done():
				t.Fatal("authority not observed")
			}
		})
	}
}

// splitHostMaybePort returns the host of an authority that may carry a port.
func splitHostMaybePort(a string) (host, port string, hasPort bool) {
	for i := len(a) - 1; i >= 0; i-- {
		if a[i] == ':' {
			return a[:i], a[i+1:], true
		}
	}
	return a, "", false
}
