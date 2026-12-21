package node

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Each client holds a real TCP socket through steering, a scoped session and
// the exit forwarder. The two independent backends stamp every response.
func TestEndToEndCapacity(t *testing.T) {
	if os.Getenv("MARMOT_E2E_CAPACITY") != "1" {
		t.Skip("requires isolated Linux runner with 100k+ descriptors")
	}
	var live [2]atomic.Int64
	listen := func(i int) uint16 {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				c, e := l.Accept()
				if e != nil {
					return
				}
				live[i].Add(1)
				go func() {
					defer live[i].Add(-1)
					defer c.Close()
					var buf [1025]byte
					buf[1024] = byte(i)
					for {
						if _, e := io.ReadFull(c, buf[:1024]); e != nil {
							return
						}
						if _, e := c.Write(buf[:]); e != nil {
							return
						}
					}
				}()
			}
		}()
		return uint16(l.Addr().(*net.TCPAddr).Port)
	}
	carrier := os.Getenv("MARMOT_E2E_CARRIER")
	if carrier == "" {
		carrier = "tcp"
	}
	t.Logf("carrier=%s", carrier)
	_, _, a, b := startDualLabCarrier(t, listen(0), listen(1), carrier)
	addr := [2]string{fmt.Sprintf("127.0.0.1:%d", a), fmt.Sprintf("127.0.0.1:%d", b)}
	single := os.Getenv("MARMOT_E2E_SINGLE") == "1"
	backend := func(j int) int {
		if single {
			return 0
		}
		return j % 2
	}
	sizes := []int{100, 1000, 10000, 20000}
	paired := os.Getenv("MARMOT_E2E_PAIRED") == "1"
	if paired {
		if single {
			t.Fatal("paired clients require two tunnels")
		}
		sizes = append(sizes, 40000)
	}
	var clients []net.Conn
	defer func() {
		for _, c := range clients {
			if c != nil {
				c.Close()
			}
		}
	}()
	for _, size := range sizes {
		clients = append(clients, make([]net.Conn, size-len(clients))...)
		for round := 0; round < 4; round++ {
			start := time.Now()
			var wg sync.WaitGroup
			var failures atomic.Int64
			times := make([]time.Duration, size)
			check := func(j int) error {
				begin := time.Now()
				defer func() { times[j] = time.Since(begin) }()
				c := clients[j]
				if c == nil {
					var e error
					c, e = net.DialTimeout("tcp4", addr[backend(j)], 5*time.Second)
					if e != nil {
						return e
					}
					clients[j] = c
				}
				return capacityExchange(c, j, backend(j), size*10+round)
			}
			workers := size
			if round == 0 {
				workers = min(size, 64)
			}
			gate := make(chan struct{})
			for w := range workers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-gate
					for j := w; j < size; j += workers {
						if e := check(j); e != nil && failures.Add(1) <= 3 {
							t.Errorf("client %d: %v", j, e)
						}
					}
				}()
			}
			close(gate)
			wg.Wait()
			elapsed := time.Since(start)
			slices.Sort(times)
			t.Logf("clients=%d round=%d p50=%v p95=%v p99=%v max=%v", size, round, times[size/2-1], times[size*95/100-1], times[size*99/100-1], times[size-1])
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			t.Logf("clients=%d round=%d backendA=%d backendB=%d failures=%d elapsed=%v heapMiB=%d goroutines=%d", size, round, live[0].Load(), live[1].Load(), failures.Load(), elapsed, m.HeapAlloc>>20, runtime.NumGoroutine())
			wantB := int64(size / 2)
			if single {
				wantB = 0
			}
			if failures.Load() != 0 || live[0].Load() != int64(size)-wantB || live[1].Load() != wantB {
				t.Fatal("capacity gate failed")
			}
		}
	}
	if paired {
		runPacedPairs(t, clients)
	}
}

func capacityExchange(c net.Conn, j, target, sequence int) error {
	if e := c.SetDeadline(time.Now().Add(20 * time.Second)); e != nil {
		return e
	}
	var sent, got [1025]byte
	binary.BigEndian.PutUint64(sent[:], uint64(j))
	binary.BigEndian.PutUint64(sent[8:], uint64(sequence))
	sent[1024] = byte(target)
	if _, e := c.Write(sent[:1024]); e != nil {
		return e
	}
	if _, e := io.ReadFull(c, got[:]); e != nil {
		return e
	}
	if got != sent {
		return fmt.Errorf("payload or backend mismatch")
	}
	return nil
}

// Each virtual user holds one existing socket per tunnel. Include scheduling
// delay and any backlog from earlier requests in the observed latency.
// A fixed epoch prevents a slow client from silently reducing offered load.
func runPacedPairs(t *testing.T, clients []net.Conn) {
	const rounds = 5
	const period = 5 * time.Second
	users := len(clients) / 2
	if users == 0 || len(clients)%2 != 0 {
		t.Fatal("expected pairs of connections")
	}
	latency := make([]time.Duration, rounds*len(clients))
	var failures atomic.Int64
	var wg sync.WaitGroup
	start := time.Now().Add(500 * time.Millisecond)
	for j, c := range clients {
		wg.Go(func() {
			offset := period * time.Duration(j/2) / time.Duration(users)
			for r := range rounds {
				due := start.Add(offset + time.Duration(r)*period)
				time.Sleep(time.Until(due))
				if err := capacityExchange(c, j, j%2, 1000000+r); err != nil {
					if failures.Add(1) <= 3 {
						t.Errorf("user=%d tunnel=%d round=%d: %v", j/2, j%2, r, err)
					}
					return
				}
				latency[r*len(clients)+j] = time.Since(due)
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(start)
	if failures.Load() != 0 {
		t.Fatalf("failed flows=%d", failures.Load())
	}
	slices.Sort(latency)
	n := len(latency)
	t.Logf("paced users=%d sockets=%d exchanges=%d elapsed=%v p50=%v p95=%v p99=%v max=%v", users, len(clients), n, elapsed, latency[n/2-1], latency[n*95/100-1], latency[n*99/100-1], latency[n-1])
}

func TestResizeLiveLanes(t *testing.T) {
	n, makeCfg, port, _ := startDualLab(t, startTaggedTCPEcho(t, ""), startTaggedTCPEcho(t, ""))
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for i, count := range []int{2, 1, 2} {
		if i > 0 {
			cfg := strings.Replace(makeCfg(0), "target_active_lanes = 2", fmt.Sprintf("target_active_lanes = %d", count), 1)
			if err := n.Reload(parseNodeCfg(t, cfg)); err != nil {
				t.Fatal(err)
			}
		}
		waitPhase06(t, 8*time.Second, func() bool {
			ts := n.Tunnels()
			return len(ts) == 2 && ts[0].ActiveLanes == count && ts[0].StandbyLanes == 0 && ts[1].ActiveLanes == 2
		})
		c.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := c.Write([]byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
		var got [1]byte
		if _, err := io.ReadFull(c, got[:]); err != nil || got[0] != byte(i) {
			t.Fatalf("after resize %d: %v %v", count, got, err)
		}
	}
}
