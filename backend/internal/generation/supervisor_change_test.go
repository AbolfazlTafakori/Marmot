package generation

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// planeStub answers the private worker protocol and records what was asked.
// refuse decides, per operation, whether the acknowledgement is withheld.
type planeStub struct {
	dir    string
	mu     sync.Mutex
	ops    []byte
	refuse func(op byte, seen int) bool
}

func newPlaneStub(t *testing.T, refuse func(op byte, seen int) bool) *planeStub {
	t.Helper()
	// Unix socket paths are short: t.TempDir with a subtest name is not.
	dir, err := os.MkdirTemp("", "plane")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	s := &planeStub{dir: dir, refuse: refuse}
	l, err := listen(filepath.Join(dir, endpoint))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { _ = l.Close(); <-done })
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			s.answer(c)
		}
	}()
	return s
}

func (s *planeStub) answer(c net.Conn) {
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	var op [1]byte
	if _, err := io.ReadFull(c, op[:]); err != nil {
		return
	}
	s.mu.Lock()
	seen := strings.Count(string(s.ops), string(op[:]))
	s.ops = append(s.ops, op[0])
	s.mu.Unlock()
	if s.refuse == nil || !s.refuse(op[0], seen) {
		_, _ = c.Write([]byte{1})
	}
}

func (s *planeStub) asked() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(slices.Clone(s.ops))
}

func (s *planeStub) worker(token string) *worker {
	return &worker{token: token, dir: s.dir, routes: &routeTable{}, done: make(chan struct{})}
}

// The old generation must keep serving whenever the new one falls short.
func TestSwitchFailureKeepsTheActivePlane(t *testing.T) {
	for _, tc := range []struct {
		name              string
		refuseOld         string
		refuseNew         string
		wantOld, wantNewN string
	}{
		{name: "active cannot pause", refuseOld: "p", wantOld: "p", wantNewN: "r"},
		{name: "candidate cannot activate", refuseNew: "a", wantOld: "pa", wantNewN: "ra"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := newPlaneStub(t, func(op byte, _ int) bool { return strings.ContainsRune(tc.refuseOld, rune(op)) })
			next := newPlaneStub(t, func(op byte, _ int) bool { return strings.ContainsRune(tc.refuseNew, rune(op)) })
			s := &supervisor{active: old.worker(firstToken), other: next.worker(nextToken)}
			if s.change(request{Action: "switch", Token: nextToken}) {
				t.Fatal("switched")
			}
			if s.active.token != firstToken || s.candidate != nil || s.retired {
				t.Fatal("cutover state changed")
			}
			if old.asked() != tc.wantOld || next.asked() != tc.wantNewN {
				t.Fatalf("old %q new %q", old.asked(), next.asked())
			}
		})
	}
}

// An entry ramps traffic onto the candidate first and backs out if it stops
// reporting ready, never pausing the old plane.
func TestSwitchRampBacksOut(t *testing.T) {
	old := newPlaneStub(t, nil)
	// Ready once, then never again.
	next := newPlaneStub(t, func(op byte, seen int) bool { return op == 'r' && seen > 0 })
	s := &supervisor{entry: true, routes: &routeTable{}, active: old.worker(firstToken), other: next.worker(nextToken)}
	close(s.other.done) // a candidate that exited ends waitReady at once
	if s.change(request{Action: "switch", Token: nextToken}) {
		t.Fatal("switched")
	}
	if s.candidate != nil || s.share != 0 || s.active.token != firstToken {
		t.Fatal("ramp left in place")
	}
	if old.asked() != "" {
		t.Fatal("old plane disturbed", old.asked())
	}
}

func TestSwitchRampCommits(t *testing.T) {
	old := newPlaneStub(t, nil)
	next := newPlaneStub(t, nil)
	s := &supervisor{entry: true, routes: &routeTable{}, active: old.worker(firstToken), other: next.worker(nextToken)}
	if !s.change(request{Action: "switch", Token: nextToken}) {
		t.Fatal("switch")
	}
	if s.active.token != nextToken || s.other.token != firstToken || s.candidate != nil || s.share != 0 {
		t.Fatal("cutover")
	}
	// Ready before the ramp, then once after each share; then activation.
	if old.asked() != "p" || next.asked() != "rrra" {
		t.Fatalf("old %q new %q", old.asked(), next.asked())
	}
}

func TestReapWaitsForOpensAndStreams(t *testing.T) {
	busy := newPlaneStub(t, func(byte, int) bool { return true })
	w := busy.worker(firstToken)
	w.opening.Store(1)
	if reap(w) || busy.asked() != "" {
		t.Fatal("reaped under an OPEN")
	}
	w.opening.Store(0)
	if reap(w) || busy.asked() != "i" {
		t.Fatal("reaped with streams", busy.asked())
	}
}

func TestWaitReadyOfAnExitedWorker(t *testing.T) {
	w := &worker{dir: "missing", done: make(chan struct{})}
	close(w.done)
	if w.waitReady() {
		t.Fatal("ready")
	}
	var none *worker
	if none.command('r') {
		t.Fatal("no worker answered")
	}
	none.stop()
}
