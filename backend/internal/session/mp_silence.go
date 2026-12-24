package session

import (
	"time"

	"marmot/internal/frame"
)

// Silence is how long the peer has not been heard on any path, including
// paths that are gone. An idle peer is heard at every probe interval, so
// several of those without a word mean it is unreachable. So does a peer that
// talks but acknowledges nothing: the route is cut one way, and a stream needs
// both.
func (s *MPSession) Silence(now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.silenceLocked(now)
}

func (s *MPSession) silenceLocked(now time.Time) time.Duration {
	last := s.lastHeard
	for _, p := range s.paths {
		if p.lastRecv.After(last) {
			last = p.lastRecv
		}
	}
	if last.IsZero() {
		return 0
	}
	silence := now.Sub(last)
	if s.lastAnswer.IsZero() {
		return max(0, silence)
	}
	answer := s.lastAnswer
	for _, p := range s.paths {
		if p.elicitCount == 0 {
			return max(0, silence) // nothing is owed on this path
		}
		if p.lastProgress.After(answer) { // a new path proves both ways
			answer = p.lastProgress
		}
	}
	return max(0, silence, now.Sub(answer))
}

// Unanswered reports whether no path answers although data is outstanding.
func (s *MPSession) Unanswered() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for _, p := range s.paths {
		if p.healthy() && p.routingStall(now).IsZero() {
			return false
		}
	}
	return true
}

// EndIfSilent ends a session whose peer has been silent for at least d, so
// that its streams stop waiting and their owners reconnect through another
// exit. A path that recovered meanwhile wins.
func (s *MPSession) EndIfSilent(d time.Duration) bool {
	s.mu.Lock()
	if s.closed || s.silenceLocked(time.Now()) < d {
		s.mu.Unlock()
		return false
	}
	s.shutdownLocked(ErrPeerUnavailable, frame.CloseNormal, false)
	return true
}
