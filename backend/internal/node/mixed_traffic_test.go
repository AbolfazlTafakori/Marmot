package node

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"marmot/internal/socketbuf"
)

func mixedOrigin(t *testing.T, tag byte) uint16 {
	l, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	port := l.Addr().(*net.TCPAddr).Port
	u, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if e != nil {
		t.Fatal(e)
	}
	socketbuf.TuneFanIn(u)
	t.Cleanup(func() { u.Close() })
	go func() {
		var b [256]byte
		for {
			n, a, e := u.ReadFromUDPAddrPort(b[:])
			if e != nil {
				return
			}
			b[0] = tag
			_, _ = u.WriteToUDPAddrPort(b[:n], a)
		}
	}()
	block := bytes.Repeat([]byte{tag}, 32768)
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				var req [64]byte
				for {
					if _, e := io.ReadFull(c, req[:]); e != nil {
						return
					}
					for {
						if _, e := c.Write(block); e != nil {
							return
						}
						if req[0] == 0 {
							break
						}
					}
				}
			}()
		}
	}()
	return uint16(port)
}

func TestMixedTraffic(t *testing.T) {
	if os.Getenv("MARMOT_MIXED") != "1" {
		t.Skip("isolated capacity lab")
	}
	users := 100
	if v := os.Getenv("MARMOT_MIXED_USERS"); v != "" {
		n, e := strconv.Atoi(v)
		if e != nil || n < 10 || n > 20000 {
			t.Fatal("users must be 10..20000")
		}
		users = n
	}
	for _, carrier := range []string{"tcp", "http2"} {
		for _, count := range []int{1, 2} {
			for _, lanes := range []int{1, 2} {
				t.Run(fmt.Sprintf("%s/%dx%d", carrier, count, lanes), func(t *testing.T) { runMixed(t, carrier, count, lanes, users) })
			}
		}
	}
}

func runMixed(t *testing.T, carrier string, count, lanes, users int) {
	origins := [2]uint16{mixedOrigin(t, 1), mixedOrigin(t, 2)}
	a, b := origins[0], origins[1]
	check := func() bool { return true }
	if os.Getenv("MARMOT_MIXED_DIRECT") != "1" {
		var n *Node
		defer func() {
			if n == nil {
				return
			}
			n.mu.RLock()
			defer n.mu.RUnlock()
			for _, tr := range n.tunnels {
				if link := tr.links["exit-r14"]; link != nil {
					if sess := link.session(); sess != nil {
						st := sess.Stats()
						t.Logf("native tx=%d rx=%d evictions=%d rejects=%d", st.DatagramsSent, st.DatagramsRecv, st.DatagramQueueEvictions, st.DatagramQueueRejects)
					}
				}
			}
		}()
		n, _, a, b = startTrafficLab(t, origins[0], origins[1], carrier, count, lanes, true)
		check = func() bool {
			ts := n.Tunnels()
			if len(ts) != count {
				return false
			}
			for _, x := range ts {
				if x.ActiveLanes != lanes || x.StandbyLanes != 0 {
					return false
				}
			}
			return true
		}
		waitPhase06(t, 8*time.Second, check)
	} else {
		t.Log("direct control without tunnel")
	}
	const duration = time.Duration(gamePackets) * gameTick
	var wg sync.WaitGroup
	gate := make(chan struct{})
	var start time.Time
	type result struct {
		lat   []time.Duration
		total int64
		err   error
	}
	results := make([]result, users)
	games := users / 5
	// Do not allocate a gigabyte of test fixtures at the start signal.
	blocks := [2][]byte{bytes.Repeat([]byte{1}, 32768), bytes.Repeat([]byte{2}, 32768)}
	warm := os.Getenv("MARMOT_MIXED_WARM") == "1"
	var ready sync.WaitGroup
	// Bound simultaneous setup but retain every connection for the timed load.
	slots := make(chan struct{}, 32)
	for i := range users {
		game := i >= count && i < count+games
		network := "tcp4"
		if game {
			network = "udp4"
		}
		addr := fmt.Sprintf("127.0.0.1:%d", []uint16{a, b}[i%count])
		c, e := net.DialTimeout(network, addr, 5*time.Second)
		if e != nil {
			close(gate)
			wg.Wait()
			t.Fatal(e)
		}
		wg.Add(1)
		if warm {
			slots <- struct{}{}
			ready.Add(1)
		}
		go func() {
			defer wg.Done()
			defer c.Close()
			r := &results[i]
			if warm {
				r.err = warmMixed(c, game, blocks[i%count], i)
				<-slots
				ready.Done()
				if r.err != nil {
					return
				}
			}
			<-gate
			if start.IsZero() {
				return
			}
			tag := byte(i%count + 1)
			end := start.Add(duration)
			r.err = func() error {
				if e := c.SetDeadline(end.Add(5 * time.Second)); e != nil {
					return e
				}
				var req [64]byte
				binary.BigEndian.PutUint32(req[1:], uint32(i))
				if i < count {
					req[0] = 1
					if _, e := c.Write(req[:]); e != nil {
						return e
					}
					block := make([]byte, 32768)
					want := blocks[i%count]
					for time.Now().Before(end) {
						if _, e := io.ReadFull(c, block); e != nil {
							return e
						}
						if !bytes.Equal(block, want) {
							return fmt.Errorf("download mismatch")
						}
						if time.Now().Before(end) {
							r.total += int64(len(block))
						}
					}
					return nil
				}
				if game {
					return playUDP(c, tag, req, start.Add(time.Duration(i-count)*gameTick/time.Duration(games)), &r.lat)
				}
				period := 5 * time.Second
				want := blocks[i%count]
				offset := time.Duration(i-count-games) * period / time.Duration(users-count-games)
				for due := start.Add(offset); due.Before(end); due = due.Add(period) {
					time.Sleep(time.Until(due))
					binary.BigEndian.PutUint64(req[8:], uint64(due.UnixNano()))
					if _, e := c.Write(req[:]); e != nil {
						return e
					}
					if e := readWebBlock(c, want); e != nil {
						return e
					}

					r.lat = append(r.lat, time.Since(due))
				}
				return nil
			}()
		}()
	}
	ready.Wait()
	if warm {
		for i, r := range results {
			if r.err != nil {
				close(gate)
				wg.Wait()
				t.Fatalf("warm client %d: %v", i, r.err)
			}
		}
		t.Logf("warmed %d clients", users)
	}
	if v := os.Getenv("MARMOT_MIXED_START"); v != "" {
		target, err := strconv.ParseInt(v, 10, 64)
		left := time.Until(time.Unix(target, 0))
		if err != nil || left < 0 || left > time.Minute {
			close(gate)
			wg.Wait()
			t.Fatalf("invalid or missed start timestamp %q", v)
		}
		time.Sleep(left)
	}
	start = time.Now()
	close(gate)
	t.Logf("load start %v", start.UTC())
	wg.Wait()
	entries := []uint16{a, b}[:count]
	if a == origins[0] {
		entries = nil
	}
	logSocketDrops(t, origins[:count], entries)
	var web, udp []time.Duration
	errors := 0
	for i, r := range results {
		if r.err != nil {
			errors++
			if errors <= 3 {
				t.Errorf("client %d: %v", i, r.err)
			}
		}
		switch {
		case i < count:
			t.Logf("download %d %.2f Mbps", i, float64(r.total)*8/duration.Seconds()/1e6)
			if r.total == 0 {
				t.Error("empty download")
			}
		case i < count+games:
			udp = append(udp, r.lat...)
		default:
			web = append(web, r.lat...)
		}
	}
	if missing := games*gamePackets - len(udp); missing != 0 {
		t.Errorf("missing UDP replies %d/%d", missing, games*gamePackets)
	}
	t.Logf("users=%d errors=%d elapsed=%v", users, errors, time.Since(start))
	for k, v := range map[string][]time.Duration{"web": web, "udp": udp} {
		slices.Sort(v)
		m := len(v)
		if m == 0 {
			t.Errorf("no samples for %s", k)
			continue
		}
		t.Logf("%s samples=%d p95=%v p99=%v max=%v", k, m, v[(95*m-1)/100], v[(99*m-1)/100], v[m-1])
	}
	if !check() {
		t.Error("unexpected lane count after load")
	}
}

const gameTick = 50 * time.Millisecond
const gamePackets = int(10 * time.Second / gameTick)

// Keep the offered packet rate independent of delayed or missing replies.
func playUDP(c net.Conn, tag byte, req [64]byte, first time.Time, lat *[]time.Duration) error {
	done := make(chan error, 1)
	go func(msg [64]byte) {
		for j := range gamePackets {
			time.Sleep(time.Until(first.Add(time.Duration(j) * gameTick)))
			binary.BigEndian.PutUint32(msg[8:], uint32(j))
			if _, e := c.Write(msg[:]); e != nil {
				done <- e
				return
			}
		}
		done <- nil
	}(req)
	var seen [gamePackets]bool
	var buf [65]byte
	req[0] = tag
	for len(*lat) < len(seen) {
		n, e := c.Read(buf[:])
		if e != nil {
			if os.IsTimeout(e) {
				break
			}
			return e
		}
		j := binary.BigEndian.Uint32(buf[8:])
		binary.BigEndian.PutUint32(req[8:], j)
		if n != len(req) || int(j) >= len(seen) || seen[j] || !bytes.Equal(buf[:n], req[:]) {
			return fmt.Errorf("invalid UDP reply %d", j)
		}
		seen[j] = true
		*lat = append(*lat, time.Since(first.Add(time.Duration(j)*gameTick)))
	}
	return <-done
}

// Linux UDP counters are per socket. Read after the load while both listeners
// are still alive. Client and exit sockets may already have closed.
func logSocketDrops(t *testing.T, origins, entries []uint16) {
	for _, file := range []string{"/proc/net/udp", "/proc/net/udp6"} {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) < 13 {
				continue
			}
			_, hex, ok := strings.Cut(f[1], ":")
			if !ok {
				continue
			}
			port, err := strconv.ParseUint(hex, 16, 16)
			if err != nil {
				continue
			}
			for role, ports := range map[string][]uint16{"origin": origins, "entry": entries} {
				if slices.Contains(ports, uint16(port)) {
					t.Logf("%s port=%d socket drops=%s", role, port, f[len(f)-1])
				}
			}
		}
	}
}

var webBuffers = sync.Pool{New: func() any { return new([32768]byte) }}

func readWebBlock(c net.Conn, want []byte) error {
	buf := webBuffers.Get().(*[32768]byte)
	defer webBuffers.Put(buf)
	if _, e := io.ReadFull(c, buf[:]); e != nil {
		return e
	}
	if !bytes.Equal(buf[:], want) {
		return fmt.Errorf("response mismatch")
	}
	return nil
}

func warmMixed(c net.Conn, game bool, want []byte, id int) error {
	if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	var req [64]byte
	binary.BigEndian.PutUint32(req[1:], uint32(id))
	req[63] = 1
	if _, err := c.Write(req[:]); err != nil {
		return err
	}
	if !game {
		return readWebBlock(c, want)
	}
	var got [65]byte
	n, err := c.Read(got[:])
	if err != nil {
		return err
	}
	req[0] = want[0]
	if !bytes.Equal(got[:n], req[:]) {
		return fmt.Errorf("warm UDP mismatch")
	}
	return nil
}
