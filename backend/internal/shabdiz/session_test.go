package shabdiz

import (
	"bytes"
	"context"
	"crypto/rand"
	"net"
	"testing"
	"time"

	"github.com/flynn/noise"
)

func identities(t *testing.T) (identity, identity) {
	t.Helper()
	a, err := noise.DH25519.GenerateKeypair(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b, err := noise.DH25519.GenerateKeypair(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	rand.Read(key)
	return identity{a, b.Public, key}, identity{b, a.Public, key}
}

func pair(t *testing.T) (*channel, *channel, *codec, *codec) {
	t.Helper()
	a, b := identities(t)
	l, r := net.Pipe()
	t.Cleanup(func() { _ = l.Close(); _ = r.Close() })
	server, client := &channel{Conn: l}, &channel{Conn: r}
	done := make(chan error, 1)
	var left *codec
	go func() {
		var err error
		left, err = server.establish(t.Context(), a, false)
		done <- err
	}()
	right, err := client.establish(t.Context(), b, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	return server, client, left, right
}

func TestRecordWindow(t *testing.T) {
	_, _, a, b := pair(t)
	var packets [][]byte
	for i := range 130 {
		data, err := a.seal(nil, []byte{byte(i)})
		if err != nil {
			t.Fatal(err)
		}
		packets = append(packets, data)
	}
	bad := bytes.Clone(packets[129])
	bad[len(bad)-1] ^= 1
	if b.open(bad) != nil || b.high != 0 {
		t.Fatal("invalid record advanced window")
	}
	for _, i := range []int{129, 65, 66, 2} {
		if !bytes.Equal(b.open(bytes.Clone(packets[i])), []byte{byte(i)}) || b.open(bytes.Clone(packets[i])) != nil {
			t.Fatalf("window at %d", i)
		}
	}
	if b.open(packets[1]) != nil {
		t.Fatal("old packet")
	}
	a.sent = 1<<32 - 1
	if _, err := a.seal(nil, []byte{1}); err == nil {
		t.Fatal("counter ceiling")
	}
}

func TestRejectUnregisteredPeer(t *testing.T) {
	a, b := identities(t)
	a.peer = make([]byte, 32)
	l, r := net.Pipe()
	defer l.Close()
	defer r.Close()
	done := make(chan error, 1)
	go func() {
		_, err := (&channel{Conn: l}).establish(t.Context(), a, false)
		done <- err
	}()
	h, err := b.handshake(true)
	if err != nil {
		t.Fatal(err)
	}
	p := propose()
	prefix := make([]byte, 9)
	prefix[8] = 1
	msg, _, _, err := h.WriteMessage(prefix, p[:])
	if err != nil {
		t.Fatal(err)
	}
	if err = (&channel{Conn: r}).write(msg); err != nil {
		t.Fatal(err)
	}
	_ = r.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	if n, _ := r.Read(make([]byte, 2)); n != 0 {
		t.Fatal("replied to unauthorized peer")
	}
	_ = r.Close()
	if <-done == nil {
		t.Fatal("accepted unauthorized peer")
	}
}

func TestSessionIsolationAndStop(t *testing.T) {
	l, r, a, b := pair(t)
	socket := func() *net.UDPConn {
		s, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	entry, echo := socket(), socket()
	server := session{ch: l, codec: a, entry: entry}
	client := session{ch: r, codec: b, target: echo.LocalAddr().(*net.UDPAddr)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{}, 2)
	for _, s := range []*session{&server, &client} {
		go func() { s.run(ctx); done <- struct{}{} }()
	}
	end := time.Now().Add(3 * time.Second)
	_ = echo.SetDeadline(end)
	users := []*net.UDPConn{socket(), socket(), socket()}
	for i, u := range users {
		_ = u.SetDeadline(end)
		if _, err := u.WriteToUDP(bytes.Repeat([]byte{byte(i)}, payloadLimit), entry.LocalAddr().(*net.UDPAddr)); err != nil {
			t.Fatal(err)
		}
	}
	var buf [maxFrame]byte
	for range users {
		n, addr, err := echo.ReadFromUDP(buf[:])
		if err != nil {
			t.Fatal(err)
		}
		if _, err = echo.WriteToUDP(buf[:n], addr); err != nil {
			t.Fatal(err)
		}
	}
	for i, u := range users {
		n, _, err := u.ReadFromUDP(buf[:])
		if err != nil || !bytes.Equal(buf[:n], bytes.Repeat([]byte{byte(i)}, payloadLimit)) {
			t.Fatal("incorrect flow", i, err)
		}
	}
	cancel()
	for range 2 {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("session did not stop")
		}
	}
}
