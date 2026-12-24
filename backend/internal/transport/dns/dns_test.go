package dns

import (
	"bytes"
	"context"
	"net/netip"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"marmot/internal/transport"
)

func TestMessagesParse(t *testing.T) {
	zone, err := encodeZone(map[string]any{"domain": "cdn.example.org"})
	if err != nil {
		t.Fatal(err)
	}
	for _, payload := range [][]byte{{1}, bytes.Repeat([]byte{0xC0}, 1300)} {
		query := appendQuery(nil, zone, payload)
		var m dnsmessage.Message
		if err := m.Unpack(query); err != nil {
			t.Fatal(err)
		}
		if len(m.Questions) != 1 || !strings.HasSuffix(m.Questions[0].Name.String(), ".cdn.example.org.") || len(m.Additionals) != 1 {
			t.Fatalf("query = %v", m.GoString())
		}
		q, got, err := queryPayload(query)
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("query payload %d bytes, %v", len(got), err)
		}
		answer := appendAnswer(nil, [2]byte(query[:2]), q, payload)
		var a dnsmessage.Message
		if err := a.Unpack(answer); err != nil {
			t.Fatal(err)
		}
		if !a.Response || a.ID != m.ID || len(a.Answers) != 1 || a.Answers[0].Header.Name != m.Questions[0].Name {
			t.Fatalf("answer = %v", a.GoString())
		}
		if got, err := answerPayload(answer); err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("answer payload %d bytes, %v", len(got), err)
		}
	}
	if _, err := encodeZone(map[string]any{"domain": "a..b"}); err == nil {
		t.Fatal("empty label accepted")
	}
}

func FuzzParse(f *testing.F) {
	zone, _ := encodeZone(nil)
	q := appendQuery(nil, zone, []byte("x"))
	f.Add(q)
	f.Add(appendAnswer(nil, [2]byte{}, q[header:len(q)-16], []byte("x")))
	f.Fuzz(func(_ *testing.T, b []byte) {
		_, _, _ = queryPayload(b)
		_, _ = answerPayload(b)
	})
}

func TestDatagrams(t *testing.T) {
	for _, opts := range []map[string]any{nil, {"mask": "secret", "pad_max": 0}} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		l, err := Transport{}.Listen(ctx, transport.ListenConfig{Addr: netip.MustParseAddrPort("127.0.0.1:0"), Options: opts})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = l.Close() }()
		c, err := Transport{}.Dial(ctx, transport.Endpoint{Addr: netip.MustParseAddrPort(l.Addr().String()), Options: opts}, netip.Addr{})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		if _, err := c.Write([]byte("hello")); err != nil {
			t.Fatal(err)
		}
		s, err := l.Accept()
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 64)
		if n, err := s.Read(buf); err != nil || string(buf[:n]) != "hello" {
			t.Fatalf("%q, %v", buf[:n], err)
		}
		if _, err := s.Write([]byte("welcome")); err != nil {
			t.Fatal(err)
		}
		if n, err := c.Read(buf); err != nil || string(buf[:n]) != "welcome" {
			t.Fatalf("%q, %v", buf[:n], err)
		}
		cd, sd := c.(transport.Datagrammer), s.(transport.Datagrammer)
		for _, dir := range [][2]transport.Datagrammer{{cd, sd}, {sd, cd}} {
			msg := bytes.Repeat([]byte{7}, dir[0].MaxDatagramSize())
			if err := dir[0].SendDatagram(msg); err != nil {
				t.Fatal(err)
			}
			got, err := dir[1].ReceiveDatagram(ctx)
			if err != nil || !bytes.Equal(got, msg) {
				t.Fatalf("%d bytes, %v", len(got), err)
			}
		}
	}
}
