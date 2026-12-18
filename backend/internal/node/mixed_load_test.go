package node

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"slices"
	"testing"
	"time"
)

// All six generator sockets use the public steering ports. Requests carry
// worker and sequence IDs. The UDP generator schedules independently of replies.
func runMixedTraffic(t *testing.T, tcpPort, udpPort uint16, reload func(int)) {
	t.Helper()
	const ticks = 3000
	const span = 30 * time.Second
	var clients []net.Conn
	for i := range 6 {
		network, port := "tcp4", tcpPort
		if i == 5 {
			network, port = "udp4", udpPort
		}
		c, err := net.DialTimeout(network, fmt.Sprintf("127.0.0.1:%d", port), 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		clients = append(clients, c)
	}
	start := time.Now()
	deadline := start.Add(span + 8*time.Second)
	type result struct {
		idx     int
		size    int
		samples []time.Duration
		err     error
	}
	out := make(chan result, 7)
	for idx, c := range clients {
		if err := c.SetDeadline(deadline); err != nil {
			t.Fatal(err)
		}
		if idx == 5 {
			continue
		}
		go func() {
			r := result{idx: idx}
			defer func() { out <- r }()
			size := 64 << 10
			if idx == 4 {
				size = 64
			}
			body := bytes.Repeat([]byte{byte(idx)}, size)
			reply := make([]byte, size)
			for seq := 0; time.Since(start) < span; seq++ {
				binary.BigEndian.PutUint64(body, uint64(seq))
				before := time.Now()
				if _, r.err = c.Write(body); r.err != nil {
					return
				}
				if _, r.err = io.ReadFull(c, reply); r.err != nil {
					return
				}
				if !bytes.Equal(body, reply) {
					r.err = fmt.Errorf("sequence %d differs", seq)
					return
				}
				r.size += size
				if idx == 4 {
					r.samples = append(r.samples, time.Since(before))
					time.Sleep(10 * time.Millisecond)
				}
			}
		}()
	}
	u := clients[5]
	go func() {
		r := result{idx: 5}
		defer func() { out <- r }()
		var msg [256]byte
		for i := range ticks {
			time.Sleep(time.Until(start.Add(time.Duration(i) * (span / ticks))))
			binary.BigEndian.PutUint64(msg[:], uint64(i))
			if _, r.err = u.Write(msg[:]); r.err != nil {
				return
			}
			r.size += len(msg)
		}
	}()
	go func() {
		r := result{idx: 6}
		defer func() { out <- r }()
		var buf [257]byte
		var expected [256]byte
		var seen [ticks]bool
		reordered := 0
		for i := range ticks {
			n, err := u.Read(buf[:])
			if err != nil {
				r.err = fmt.Errorf("first missing UDP sequence %d: %w", slices.Index(seen[:], false), err)
				return
			}
			seq := binary.BigEndian.Uint64(buf[:8])
			if seq >= ticks || seen[seq] {
				r.err = fmt.Errorf("UDP duplicate or invalid sequence %d", seq)
				return
			}
			seen[seq] = true
			if int(seq) != i {
				reordered++
			}
			binary.BigEndian.PutUint64(expected[:], seq)
			if !bytes.Equal(buf[:n], expected[:]) {
				r.err = fmt.Errorf("UDP payload %d mismatch", seq)
				return
			}
			r.size += n
			r.samples = append(r.samples, time.Since(start.Add(time.Duration(seq)*(span/ticks))))
		}
		t.Logf("UDP out-of-order positions=%d", reordered)
	}()
	for i := range 100 {
		time.Sleep(time.Until(start.Add(time.Duration(i) * span / 100)))
		reload(i)
	}
	total := 0
	for range 7 {
		r := <-out
		if r.err != nil || r.size == 0 {
			t.Errorf("worker=%d bytes=%d error=%v", r.idx, r.size, r.err)
		}
		if r.idx < 4 {
			total += r.size
		}
		if n := len(r.samples); n > 0 {
			slices.Sort(r.samples)
			t.Logf("worker=%d samples=%d p99_ms=%.3f", r.idx, n, float64(r.samples[(99*n-1)/100].Microseconds())/1000)
		}
	}
	t.Logf("verified bulk MiB=%.2f elapsed=%v", float64(total)/(1<<20), time.Since(start))
}
