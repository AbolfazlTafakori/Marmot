package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestIdleHandshake(t *testing.T) {
	dir := t.TempDir()
	var idle atomic.Bool
	l, err := maintenanceSocket(dir, idle.Load)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := waitIdle(ctx, dir); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	idle.Store(true)
	if err := cmdDrain([]string{dir}); err != nil {
		t.Fatal(err)
	}
}
