package generation

import (
	"context"
	"io"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/steering"
)

func TestRampAndRollback(t *testing.T) {
	a, b := &worker{}, &worker{}
	s := &supervisor{active: a}
	for _, share := range []uint64{1, 5, 10, 0} {
		s.ramp(b, share)
		var got uint64
		for range 100 {
			if s.pick() == b {
				got++
			}
		}
		if got != share*10 {
			t.Fatal(got)
		}
	}
	s.ramp(nil, 0)
	if s.pick() != a {
		t.Fatal("rollback")
	}
}
func TestFlowPinning(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	defer wg.Wait()
	r := steering.Rule{TargetPort: 1234, Class: core.ClassTunneled, Protos: []core.Proto{core.ProtoTCP}}
	firstOpen := make(chan struct{})
	allowReply := make(chan struct{})
	start := func(marker byte) *worker {
		table := &routeTable{rules: []steering.Rule{r}, bySocket: map[socketKey]int{{proto: core.ProtoTCP}: 0}}
		if marker == 2 {
			// A lexically earlier service changes the old rule's private index.
			table.rules = []steering.Rule{{TargetPort: 5678}, r}
			table.bySocket[socketKey{proto: core.ProtoTCP}] = 1
		}
		dir := t.TempDir()
		l, err := listen(dir + "/" + endpoint)
		if err != nil {
			t.Fatal(err)
		}
		deferClose := context.AfterFunc(ctx, func() { _ = l.Close() })
		wg.Go(func() {
			defer func() { _ = l.Close() }()
			defer deferClose()
			c, e := l.Accept()
			if e != nil {
				return
			}
			defer func() { _ = c.Close() }()
			_ = c.SetDeadline(time.Now().Add(4 * time.Second))
			var op [1]byte
			if _, e = io.ReadFull(c, op[:]); e != nil {
				return
			}
			if _, _, e = table.readOpen(c, op[0]); e != nil {
				return
			}
			if marker == 1 {
				close(firstOpen)
				select {
				case <-allowReply:
				case <-ctx.Done():
					return
				}
			}
			_, _ = c.Write([]byte{1})
			for {
				if _, e = io.ReadFull(c, op[:]); e != nil {
					return
				}
				_, _ = c.Write([]byte{marker})
			}
		})
		return &worker{dir: dir, routes: table}
	}
	s := &supervisor{active: start(1)}
	open := func() io.ReadWriteCloser {
		c, e := s.Open(ctx, r, frame.StreamHeader{Proto: core.ProtoTCP, Class: core.ClassTunneled, TargetPort: 1234, Client: netip.MustParseAddrPort("192.0.2.1:2345")})
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	check := func(c io.ReadWriter, want byte) {
		var p [1]byte
		if _, e := c.Write(p[:]); e != nil {
			t.Fatal(e)
		}
		if _, e := io.ReadFull(c, p[:]); e != nil || p[0] != want {
			t.Fatal(p, e)
		}
	}
	first := s.active
	oldResult := make(chan io.ReadWriteCloser, 1)
	wg.Go(func() {
		c, e := s.Open(ctx, r, frame.StreamHeader{Proto: core.ProtoTCP, Class: core.ClassTunneled, TargetPort: 1234, Client: netip.MustParseAddrPort("192.0.2.1:2346")})
		if e != nil {
			t.Error(e)
		}
		oldResult <- c
	})
	select {
	case <-firstOpen:
	case <-ctx.Done():
		t.Fatal("OPEN did not reach old worker")
	}
	if first.opening.Load() != 1 || reap(first) {
		t.Fatal("old OPEN not pinned")
	}
	next := start(2)
	ramped := make(chan struct{})
	wg.Go(func() { s.ramp(next, 10); close(ramped) })
	select {
	case <-ramped:
	case <-time.After(time.Second):
		t.Fatal("ramp blocked on old OPEN")
	}
	fresh := open()
	defer func() { _ = fresh.Close() }()
	check(fresh, 2)
	close(allowReply)
	old := <-oldResult
	if old == nil || first.opening.Load() != 0 {
		t.Fatal("old OPEN failed or leaked")
	}
	defer func() { _ = old.Close() }()
	check(old, 1)
	s.ramp(nil, 0)
	check(fresh, 2)
	check(old, 1)
}

func TestOpenDuringPendingPanelPause(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	l, err := listen(t.TempDir() + "/" + endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	commands := make(chan workerCommand)
	go dispatchWorker(ctx, l, commands, func(op byte, c net.Conn) {
		defer func() { _ = c.Close() }()
		_, _ = c.Write([]byte{op})
	})
	dial := func(op byte) net.Conn {
		c, e := net.Dial("unix", l.Addr().String())
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { _ = c.Close() })
		_ = c.SetDeadline(time.Now().Add(time.Second))
		if _, e = c.Write([]byte{op}); e != nil {
			t.Fatal(e)
		}
		return c
	}
	dial('p')
	select {
	case cmd := <-commands:
		if cmd.op != 'p' {
			t.Fatal(cmd.op)
		}
		defer func() { _ = cmd.conn.Close() }()
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for _, op := range []byte{'o', 'O'} {
		c := dial(op)
		var got [1]byte
		if _, e := io.ReadFull(c, got[:]); e != nil || got[0] != op {
			t.Fatalf("blocked OPEN: %v %v", got, e)
		}
	}
}
