package masque

import (
	"bytes"
	"context"
	"io"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/testcert"
	"marmot/internal/transport"
)

func TestMASQUE(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	tr := carrier{}
	addr := netip.MustParseAddrPort("127.0.0.1:0")
	if l, err := tr.Listen(ctx, transport.ListenConfig{Addr: addr}); err == nil {
		_ = l.Close()
		t.Fatal("missing certificate accepted")
	}
	opts, ca := testcert.Loopback(t)
	l, err := tr.Listen(ctx, transport.ListenConfig{Addr: addr, Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ep := transport.Endpoint{Addr: netip.MustParseAddrPort(l.Addr().String())}
	for _, bad := range []map[string]any{nil, {"ca_pem": "invalid"}, {"ca_pem": string(ca), "sni": "wrong.invalid"}} {
		ep.Options = bad
		if c, err := tr.Dial(ctx, ep, addr.Addr()); err == nil {
			_ = c.Close()
			t.Fatal("unverified server")
		}
	}
	ep.Options = map[string]any{"ca_pem": string(ca)}
	c, err := tr.Dial(ctx, ep, addr.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = l.Accept(); err == nil {
		t.Fatal("closed listener accepted")
	}
	for _, pair := range [][2]transport.Conn{{c, s}, {s, c}} {
		a, b := pair[0], pair[1]
		if _, ok := a.(transport.Unpaced); ok {
			t.Fatal("double pacing")
		}
		if _, ok := a.(transport.DatagramOnly); !ok {
			t.Fatal("stream fallback")
		}
		if err = b.(interface{ SetDeadline(time.Time) error }).SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err = a.Write([]byte("hello")); err != nil {
			t.Fatal(err)
		}
		var got [5]byte
		if _, err = io.ReadFull(b, got[:]); err != nil || string(got[:]) != "hello" {
			t.Fatal(err, got)
		}
		send, recv := a.(transport.Datagrammer), b.(transport.Datagrammer)
		data := bytes.Repeat([]byte{9}, send.MaxDatagramSize())
		if send.SendDatagram(append(data, 0)) == nil {
			t.Fatal("oversize accepted")
		}
		if err = send.SendDatagram(data); err != nil {
			t.Fatal(err)
		}
		pkt, err := recv.ReceiveDatagram(ctx)
		if err != nil || !bytes.Equal(pkt, data) {
			t.Fatal(err, len(pkt))
		}
	}
}
