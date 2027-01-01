package node

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"testing"

	"marmot/internal/mesh"
	"marmot/internal/session"
	"marmot/internal/transport"
)

// v1Session records how paths are joined to a session with fixed paths.
type v1Session struct {
	session.PeerSession
	paths   []session.PathInfo
	rotates []bool
	joinErr error
}

func (s *v1Session) Stats() session.ConnStats { return session.ConnStats{Paths: s.paths} }
func (s *v1Session) Done() <-chan struct{}    { return nil }
func (s *v1Session) Join(_ context.Context, conn transport.Conn, _ session.PathMeta, rotate bool) error {
	_ = conn.Close()
	s.rotates = append(s.rotates, rotate)
	return s.joinErr
}

func movingLink(cands ...mesh.Candidate) *peerLink {
	return &peerLink{
		plan: mesh.NewPlanner(cands, nil),
		deps: linkDeps{log: slog.New(slog.DiscardHandler), events: newEventBus()},
	}
}

func listeningCandidate(t *testing.T) mesh.Candidate {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return mesh.Candidate{Transport: "tcp", Remote: netip.MustParseAddrPort(l.Addr().String())}
}

func relayedPath() session.PathInfo {
	return session.PathInfo{ID: 1, Active: true, Meta: session.PathMeta{Transport: mesh.TransportRelay, Remote: "via:r"}}
}

func TestRotateReplacesTheActivePath(t *testing.T) {
	l := movingLink(listeningCandidate(t))
	s := &v1Session{paths: []session.PathInfo{{ID: 1, Active: true}, {ID: 2}}}
	l.rotate(t.Context(), s)
	if len(s.rotates) != 1 || !s.rotates[0] || l.deps.events.snapshotCounts()[EventRotation] != 1 {
		t.Fatal(s.rotates)
	}
	s.joinErr = errors.New("refused")
	l.rotate(t.Context(), s)
	if len(s.rotates) != 2 || l.deps.events.snapshotCounts()[EventRotation] != 1 || len(l.plan.Quarantined()) != 1 {
		t.Fatal("failed rotation not recorded", s.rotates)
	}
	// Every route held: nothing is dialed.
	l.rotate(t.Context(), s)
	if len(s.rotates) != 2 {
		t.Fatal("dialed a held route")
	}
}

func TestLeaveRelayV1(t *testing.T) {
	l := movingLink(listeningCandidate(t))
	direct := &v1Session{paths: []session.PathInfo{{ID: 1, Active: true}}}
	if l.leaveRelay(t.Context(), direct) || len(direct.rotates) != 0 {
		t.Fatal("moved a direct session")
	}
	s := &v1Session{paths: []session.PathInfo{relayedPath()}, joinErr: errors.New("still down")}
	if l.leaveRelay(t.Context(), s) || len(l.plan.Quarantined()) != 1 {
		t.Fatal("failed direct route not held")
	}
	if l.leaveRelay(t.Context(), s) || len(s.rotates) != 1 {
		t.Fatal("dialed a held route")
	}
	l = movingLink(listeningCandidate(t))
	s.joinErr = nil
	if !l.leaveRelay(t.Context(), s) || !s.rotates[1] {
		t.Fatal("stayed on the relay", s.rotates)
	}
}
