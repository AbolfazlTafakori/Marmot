package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"
)

// The socket lives inside the service's 0700 state directory. No HTTP or
// network client can request maintenance.
const drainSocket = ".fleet-maintenance"

func maintenanceSocket(dir string, hold func() bool) (io.Closer, error) {
	path := filepath.Join(dir, drainSocket)
	if info, e := os.Lstat(path); e == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("maintenance path occupied")
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		_ = l.Close()
		return nil, err
	}
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			_ = c.SetDeadline(time.Now().Add(time.Second))
			var req [4]byte
			if _, e = io.ReadFull(c, req[:]); e == nil && string(req[:]) == "idle" {
				reply := byte(0)
				if hold() {
					reply = 1
				}
				_, _ = c.Write([]byte{reply})
			}
			_ = c.Close()
		}
	}()
	return l, nil
}

func cmdDrain(args []string) error {
	if len(args) != 1 || !filepath.IsAbs(args[0]) {
		return errors.New("expected absolute fleet state directory")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return waitIdle(ctx, args[0])
}

func waitIdle(ctx context.Context, dir string) error {
	for {
		var dial net.Dialer
		c, err := dial.DialContext(ctx, "unix", filepath.Join(dir, drainSocket))
		if err != nil {
			return err
		}
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		var b [1]byte
		if _, err = c.Write([]byte("idle")); err == nil {
			_, err = io.ReadFull(c, b[:])
		}
		_ = c.Close()
		if err != nil {
			return err
		}
		if b[0] == 1 {
			return nil
		}
		if b[0] != 0 {
			return errors.New("invalid maintenance response")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}
