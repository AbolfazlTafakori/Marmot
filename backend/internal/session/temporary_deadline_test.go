package session

import (
	"context"
	"testing"
	"time"
)

func TestTemporaryDeadlineJoinsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	release := make(chan struct{})
	cleared := make(chan struct{})
	clearDeadline := temporaryDeadline(ctx, time.Time{}, func(d time.Time) error {
		if d.IsZero() {
			close(cleared)
			return nil
		}
		close(started)
		<-release
		return nil
	})
	cancel()
	<-started
	go clearDeadline()
	select {
	case <-cleared:
		close(release)
		t.Fatal("cleared before cancellation callback finished")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	select {
	case <-cleared:
	case <-time.After(time.Second):
		t.Fatal("deadline not cleared")
	}
}
