package provision

import (
	"context"
	"io"
	"net/netip"
	"os"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/serviceprofile"
	"marmot/internal/transport"
)

// Run the actual dial and listener options emitted by the deployment compiler.
func TestDirectFleetWire(t *testing.T) {
	for _, mode := range transport.Names() {
		if serviceprofile.Managed(mode) || rawCarrier(mode) { // raw sockets need privileges
			continue
		}
		t.Run(mode, func(t *testing.T) {
			p := example()
			p.Mode = mode
			p.Entries = p.Entries[:1]
			p.Exits = p.Exits[:1]
			ls, err := p.compile()
			if err != nil {
				t.Fatal(err)
			}
			t.Chdir(t.TempDir())
			if err := os.Mkdir("fleet", 0700); err != nil {
				t.Fatal(err)
			}
			for name, data := range ls["de"].files {
				if err := os.WriteFile("fleet/"+name, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			keys := map[string]string{}
			for _, h := range p.hosts() {
				k, e := crypto.GenerateIdentity()
				if e != nil {
					t.Fatal(e)
				}
				keys[h.ID] = config.FormatPublicKey(k.PublicKey())
			}
			parse := func(h Host) *config.Config {
				raw, e := p.render(h, keys, ls[h.ID])
				if e != nil {
					t.Fatal(e)
				}
				c, e := config.Parse(raw)
				if e != nil {
					t.Fatal(e)
				}
				return c.Config
			}
			in := parse(p.Entries[0]).Peers[0].Endpoints[0]
			out := parse(p.Exits[0]).TransportListen[0]
			tr, err := transport.Get(in.Transport)
			if err != nil || in.Transport != out.Transport {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			addr := netip.MustParseAddrPort("127.0.0.1:0")
			listener, err := tr.Listen(ctx, transport.ListenConfig{Addr: addr, Options: out.Options})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = listener.Close() }()
			got := make(chan error, 1)
			go func() {
				conn, e := listener.Accept()
				if e != nil {
					got <- e
					return
				}
				defer func() { _ = conn.Close() }()
				b := make([]byte, 5)
				if _, e = io.ReadFull(conn, b); e == nil && string(b) != "fleet" {
					e = io.ErrUnexpectedEOF
				}
				got <- e
			}()
			conn, err := tr.Dial(ctx, transport.Endpoint{Addr: netip.MustParseAddrPort(listener.Addr().String()), Options: in.Options}, addr.Addr())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			if _, err = conn.Write([]byte("fleet")); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-got:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}
