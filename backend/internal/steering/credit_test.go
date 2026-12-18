package steering

import (
	"context"
	"net"
	"sync"
	"testing"

	"marmot/internal/core"
)

type synchronizedReader struct {
	net.Conn
	ready *sync.WaitGroup
}

func (c synchronizedReader) Read(b []byte) (int, error) {
	c.ready.Done()
	c.ready.Wait()
	return copy(b, "abcd"), nil
}

func TestQuotaSimultaneousServiceReads(t *testing.T) {
	p := &port{quota: core.NewQuotaCounter(4)}
	var ready sync.WaitGroup
	ready.Add(2)
	results := make(chan int, 2)
	for range 2 {
		client, server := net.Pipe()
		defer client.Close()
		defer server.Close()
		c := &countedConn{Conn: synchronizedReader{client, &ready}, ctx: context.Background(), p: p, in: &p.bytesIn}
		go func() { var b [4]byte; n, _ := c.Read(b[:]); results <- n }()
	}
	first, second := <-results, <-results
	if first+second != 4 || p.bytesIn.Load() != 4 || p.quota.Used() != 4 {
		t.Fatal(first, second, p.bytesIn.Load(), p.quota.Used())
	}
}
