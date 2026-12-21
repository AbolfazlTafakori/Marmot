package generation

import (
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"marmot/internal/node"
	"marmot/internal/steering"
)

// Counters move exactly once from a worker to closed. A failed scrape
// retains its last reading so the traffic sampler never sees a false reset.
type ledger struct {
	countFile string
	mu        sync.Mutex
	live      map[string]node.Status
	closed    node.Status
	ports     func() []steering.PortStatus
}

func (l *ledger) add(dir string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.live == nil {
		l.live = map[string]node.Status{}
	}
	l.live[dir] = node.Status{}
	l.publishCount()
}
func (l *ledger) read(dir string) node.Status {
	if st, ok := fetch(filepath.Join(dir, ".meter")); ok {
		l.live[dir] = st
	}
	return l.live[dir]
}
func (l *ledger) fold(dir string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.live[dir]; !ok {
		return
	}
	combine(&l.closed, l.read(dir), false)
	delete(l.live, dir)
	l.publishCount()
}

// Publish only on membership changes. Atomic rename keeps workers from
// reading a partially written count during a live switch.
func (l *ledger) publishCount() {
	if l.countFile == "" {
		return
	}
	tmp, e := os.CreateTemp(filepath.Dir(l.countFile), ".count-*")
	if e == nil {
		defer func() { _ = os.Remove(tmp.Name()) }()
		_, e = tmp.WriteString(strconv.Itoa(len(l.live)))
		if err := tmp.Close(); e == nil {
			e = err
		}
		if e == nil {
			e = os.Rename(tmp.Name(), l.countFile)
		}
	}
	if e != nil {
		slog.Warn("cannot publish generation count", "error", e)
	}
}
func (l *ledger) snapshot() node.Status {
	l.mu.Lock()
	defer l.mu.Unlock()
	var all node.Status
	combine(&all, l.closed, false)
	type result struct {
		dir string
		st  node.Status
		ok  bool
	}
	readings := make(chan result, len(l.live))
	for dir := range l.live {
		go func() { st, ok := fetch(filepath.Join(dir, ".meter")); readings <- result{dir, st, ok} }()
	}
	for range len(l.live) {
		r := <-readings
		if r.ok {
			l.live[r.dir] = r.st
		}
		combine(&all, l.live[r.dir], true)
	}
	if l.ports != nil {
		all.Ports = l.ports()
	}
	return all
}
func combine(dst *node.Status, src node.Status, live bool) {
	for _, p := range src.Peers {
		i := 0
		for i < len(dst.Peers) && dst.Peers[i].ID != p.ID {
			i++
		}
		if i == len(dst.Peers) {
			dst.Peers = append(dst.Peers, node.PeerStatus{ID: p.ID})
		}
		d := &dst.Peers[i]
		d.BytesSent += p.BytesSent
		d.BytesRecv += p.BytesRecv
		if live {
			d.Sessions = append(d.Sessions, p.Sessions...)
		}
	}
	a, b := &dst.Forwarder, src.Forwarder
	a.BytesIn += b.BytesIn
	a.BytesOut += b.BytesOut
	a.Streams += b.Streams
	a.Refused += b.Refused
	dst.Transit.Bytes += src.Transit.Bytes
	if live {
		a.Active += b.Active
		dst.Transit.Active += src.Transit.Active
	}
}

// Aggregate replaces counters only. A retired worker cannot make the
// current generation ready or change the current routing policy.
func Aggregate(st *node.Status) {
	all, ok := fetch("../.totals")
	if !ok {
		return
	}
	for i := range st.Peers {
		p := &st.Peers[i]
		for _, a := range all.Peers {
			if p.ID == a.ID {
				p.BytesSent, p.BytesRecv, p.Sessions = a.BytesSent, a.BytesRecv, a.Sessions
				break
			}
		}
	}
	st.Forwarder, st.Transit, st.Ports = all.Forwarder, all.Transit, all.Ports
}
func fetch(path string) (node.Status, bool) {
	var st node.Status
	c, e := net.DialTimeout("unix", path, 200*time.Millisecond)
	if e != nil {
		return st, false
	}
	defer func() { _ = c.Close() }()
	timeout := 1500 * time.Millisecond
	if path == "../.totals" {
		timeout = 3 * time.Second
	}
	_ = c.SetDeadline(time.Now().Add(timeout))
	err := json.NewDecoder(io.LimitReader(c, 8<<20)).Decode(&st)
	return st, err == nil
}

// Encode before starting the socket write budget. With many generations,
// assembling and encoding the inventory can outlast the old write deadline.
func writeSnapshot(c net.Conn, value node.Status) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := c.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		return err
	}
	_, err = c.Write(data)
	return err
}
func publish(path string, read func() node.Status) (func(), error) {
	l, e := listen(path)
	if e != nil {
		return nil, e
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			if err := writeSnapshot(c, read()); err != nil {
				slog.Warn("generation statistics delivery failed", "socket", filepath.Base(path), "err", err)
			}
			_ = c.Close()
		}
	}()
	return func() { _ = l.Close(); <-done }, nil
}
