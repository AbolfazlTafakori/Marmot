package cover

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"marmot/internal/transport"
)

// Anyone who reaches the listener can send these requests. A second upload
// under one id must not yield a second tunnel over the same pair: closing both
// used to close one channel twice and end the process.
func TestTideDuplicateUploadGivesOneTunnel(t *testing.T) {
	l, err := TideTransport{}.Listen(context.Background(), transport.ListenConfig{
		Addr: netip.MustParseAddrPort("127.0.0.1:0"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	accepted := make(chan transport.Conn, 2)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			accepted <- c
		}
	}()

	send := func(method, path string) net.Conn {
		t.Helper()
		c, err := net.Dial("tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		req := method + " " + path + " HTTP/1.1\r\nHost: x\r\n" + tideHeader + ": same\r\nTransfer-Encoding: chunked\r\n\r\n"
		if _, err := io.WriteString(c, req); err != nil {
			t.Fatal(err)
		}
		return c
	}
	// Each upload is answered before its half is recorded, so wait for both
	// answers and give the handlers a moment before pairing them.
	for range 2 {
		c := send("POST", tideUpload)
		if err := readResponse(bufio.NewReader(c)); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(100 * time.Millisecond)
	send("GET", tideWatch)

	var conns []transport.Conn
	wait := time.After(2 * time.Second)
	for done := false; !done; {
		select {
		case c := <-accepted:
			conns = append(conns, c)
		case <-wait:
			done = true
		}
	}
	if len(conns) != 1 {
		t.Fatalf("%d tunnels from one pair of requests", len(conns))
	}
	// Closing twice is allowed for a net.Conn.
	_ = conns[0].Close()
	_ = conns[0].Close()
}
