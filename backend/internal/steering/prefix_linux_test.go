package steering

import (
	"bytes"
	"context"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/session"
)

func TestQueuedPrefix(t *testing.T) {
	for _, network := range []string{"tcp", "unix"} {
		t.Run(network, func(t *testing.T) {
			addr := "127.0.0.1:0"
			if network == "unix" {
				addr = filepath.Join(t.TempDir(), "s")
			}
			ln, err := net.Listen(network, addr)
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			client, err := net.Dial(network, ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			c, err := ln.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(2 * time.Second))
			if b := readPrefix(c); len(b) != 0 {
				t.Fatal("unexpected data")
			}
			want := bytes.Repeat([]byte("abcd"), 1500)
			if _, err = client.Write(want); err != nil {
				t.Fatal(err)
			}
			if err = client.Close(); err != nil {
				t.Fatal(err)
			}
			var prefix []byte
			for until := time.Now().Add(time.Second); len(prefix) == 0 && time.Now().Before(until); {
				prefix = readPrefix(c)
				if len(prefix) == 0 {
					time.Sleep(time.Millisecond)
				}
			}
			if len(prefix) == 0 || len(prefix) > 2048 {
				t.Fatalf("prefix length %d", len(prefix))
			}
			rest, err := io.ReadAll(c)
			if err != nil || !bytes.Equal(append(prefix, rest...), want) {
				t.Fatalf("corrupted payload: %v", err)
			}
		})
	}
}

type prefixProbe struct {
	calls int
	data  []byte
}

func (p *prefixProbe) Open(context.Context, Rule, frame.StreamHeader) (session.Stream, error) {
	return nil, nil
}

func (p *prefixProbe) OpenWithPrefix(_ context.Context, _ Rule, _ frame.StreamHeader, read PrefixReader) (session.Stream, error) {
	p.calls++
	var err error
	p.data, err = read()
	return nil, err
}

func TestPrefixChargeOnce(t *testing.T) {
	ln, err := net.Listen("unix", filepath.Join(t.TempDir(), "probe"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err := net.Dial("unix", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err = client.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	probe := new(prefixProbe)
	p := &port{quota: core.NewQuotaCounter(0)}
	cc := &countedConn{Conn: conn, p: p, ctx: t.Context(), in: &p.bytesIn}
	hdr := frame.StreamHeader{Proto: core.ProtoTCP}
	for _, r := range []Rule{{QuotaBytes: 1}, {RateBps: 10}} {
		if _, err = OpenTCP(t.Context(), probe, r, hdr, conn, cc.chargeRead); err != nil {
			t.Fatal(err)
		}
	}
	if probe.calls != 0 || p.bytesIn.Load() != 0 {
		t.Fatal("limited service prefetched bytes")
	}
	if _, err = OpenTCP(t.Context(), probe, Rule{}, hdr, conn, cc.chargeRead); err != nil {
		t.Fatal(err)
	}
	if probe.calls != 1 || string(probe.data) != "hello" || p.bytesIn.Load() != 5 || p.quota.Used() != 5 {
		t.Fatal("wrong prefix or charge")
	}
}
