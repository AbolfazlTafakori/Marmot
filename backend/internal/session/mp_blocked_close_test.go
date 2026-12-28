package session

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// A carrier that takes no more datagrams holds the path's writer inside
// SendDatagram. Close must still return: after closeGrace it closes the
// connection under the writer.
func TestCloseDuringBlockedDatagramWrite(t *testing.T) {
	var frozen atomic.Bool
	blocked := make(chan struct{}, 1)
	n := 0
	a, b := newV2Datagram(t, 1, 0, 0, 0, func(c *dgConn) {
		if n++; n != 1 { // the initiator's end
			return
		}
		c.impair = func(d []byte) {
			if frozen.Load() {
				signal(blocked)
				<-c.closed
				return
			}
			select {
			case c.out <- append([]byte(nil), d...):
			case <-c.closed:
			}
		}
	})
	echo(b)
	if err := roundTrip(t, a, testHeader, 4<<10, 1); err != nil {
		t.Fatal(err)
	}
	frozen.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	st, err := a.OpenStream(ctx, testHeader)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	select {
	case <-blocked:
	case <-ctx.Done():
		t.Fatal("the writer never blocked")
	}
	done := make(chan struct{})
	go func() { _ = a.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(closeGrace + 5*time.Second):
		t.Fatal("Close hung behind a blocked write")
	}
}

// Wake-ups adopted from a path survive the removal of the path that adopted
// them: its reader releases them on the way out.
func TestAdoptedWakeSurvivesPathRemoval(t *testing.T) {
	a, b := newV2Datagram(t, 2, 0, 1, 1)
	if _, err := a.OpenStream(t.Context(), testHeader); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.AcceptStream(t.Context()); err != nil {
		t.Fatal(err)
	}
	s := b.(*MPSession)
	s.mu.Lock()
	silent, live := s.order[0], s.order[1]
	var st *mpStream
	for _, st = range s.streams {
	}
	st.wakeHeld = true
	silent.heldWakes = append(silent.heldWakes, st)
	live.adoptWakesLocked(silent)
	if len(silent.heldWakes) != 0 || silent.heldPkts != 0 || len(live.heldWakes) == 0 {
		s.mu.Unlock()
		t.Fatal("wake-up not moved")
	}
	s.mu.Unlock()

	s.pathFailed(live, errPathTimeout)
	// errPathTimeout is ignored for a path that is not stalled.
	s.pathFailed(live, context.Canceled)
	waitFor(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return !st.wakeHeld
	})
}
