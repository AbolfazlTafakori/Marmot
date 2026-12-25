package tcp

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/transport"
)

// tinySOCKS5 accepts one no-auth CONNECT and pipes it to the target, so the
// SOCKS path can be tested without an external proxy.
func tinySOCKS5(t *testing.T) net.Addr {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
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
			go serveSOCKS(c)
		}
	}()
	return l.Addr()
}

func serveSOCKS(c net.Conn) {
	defer func() { _ = c.Close() }()
	buf := make([]byte, 262)
	if _, err := io.ReadFull(c, buf[:2]); err != nil { // ver, nmethods
		return
	}
	if _, err := io.ReadFull(c, buf[:buf[1]]); err != nil {
		return
	}
	if _, err := c.Write([]byte{5, 0}); err != nil { // no auth
		return
	}
	if _, err := io.ReadFull(c, buf[:4]); err != nil { // ver, cmd, rsv, atyp
		return
	}
	var host string
	switch buf[3] {
	case 1:
		if _, err := io.ReadFull(c, buf[:4]); err != nil {
			return
		}
		host = net.IP(buf[:4]).String()
	case 3:
		if _, err := io.ReadFull(c, buf[:1]); err != nil {
			return
		}
		n := int(buf[0])
		if _, err := io.ReadFull(c, buf[:n]); err != nil {
			return
		}
		host = string(buf[:n])
	default:
		return
	}
	if _, err := io.ReadFull(c, buf[:2]); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(buf[:2])
	target, err := net.Dial("tcp", net.JoinHostPort(host, itoa(port)))
	if err != nil {
		_, _ = c.Write([]byte{5, 1, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer func() { _ = target.Close() }()
	_, _ = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	go func() { _, _ = io.Copy(target, c) }()
	_, _ = io.Copy(c, target)
}

func itoa(p uint16) string {
	return netip.AddrPortFrom(netip.IPv4Unspecified(), p).String()[len("0.0.0.0:"):]
}

func TestTCPViaSOCKS(t *testing.T) {
	// An echo target.
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = echo.Close() }()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); _ = c.Close() }()
		}
	}()
	socks := tinySOCKS5(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := Transport{}.Dial(ctx, transport.Endpoint{
		Addr:    netip.MustParseAddrPort(echo.Addr().String()),
		Options: map[string]any{"socks": socks.String()},
	}, netip.Addr{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	msg := []byte("through the proxy")
	go func() { _, _ = c.Write(msg) }()
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(c, got); err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("%q %v", got, err)
	}
	// A bad proxy address fails to dial.
	if cc, e := (Transport{}).Dial(ctx, transport.Endpoint{Addr: netip.MustParseAddrPort(echo.Addr().String()), Options: map[string]any{"socks": "127.0.0.1:1"}}, netip.Addr{}); e == nil {
		_ = cc.Close()
		t.Fatal("dialed through a dead proxy")
	}
}
