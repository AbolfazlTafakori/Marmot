package node

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"
)

// Isolate sustained HTTP/2 transfer from connect and stream setup costs.
func TestHTTP2BulkCapacity(t *testing.T) {
	if os.Getenv("MARMOT_HTTP2_BULK") != "1" {
		t.Skip("requires isolated runner")
	}
	_, _, a, b := startDualLabCarrier(t, startTaggedTCPEcho(t, ""), startTaggedTCPEcho(t, ""), "http2")
	const streams, blocks, size = 64, 128, 32 << 10
	var clients [streams]net.Conn
	for i := range clients {
		c, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", []uint16{a, b}[i%2]), 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		clients[i] = c
		if err = c.SetDeadline(time.Now().Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if _, err = c.Write([]byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
		var reply [1]byte
		if _, err = io.ReadFull(c, reply[:]); err != nil || reply[0] != byte(i) {
			t.Fatalf("warmup %d: %v", i, err)
		}
	}
	var wg sync.WaitGroup
	gate := make(chan struct{})
	for i, c := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sent, got := bytes.Repeat([]byte{byte(i)}, size), make([]byte, size)
			<-gate
			for j := range blocks {
				binary.BigEndian.PutUint64(sent, uint64(i*blocks+j))
				if _, err := c.Write(sent); err != nil {
					t.Error(err)
					return
				}
				if _, err := io.ReadFull(c, got); err != nil || !bytes.Equal(got, sent) {
					t.Errorf("stream %d block %d: %v", i, j, err)
					return
				}
			}
		}()
	}
	start := time.Now()
	close(gate)
	wg.Wait()
	if !t.Failed() {
		t.Logf("HTTP/2 verified payload MiB/s per direction %.2f", float64(streams*blocks*size)/(1<<20)/time.Since(start).Seconds())
	}
}
