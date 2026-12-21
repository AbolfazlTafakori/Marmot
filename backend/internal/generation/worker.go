// Package generation separates stable fleet sockets from replaceable data planes.
// The private worker socket carries one stream per flow or one control byte.
package generation

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"time"

	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/node"
	"marmot/internal/session"
	"marmot/internal/steering"
)

const endpoint = ".plane"

var errUnavailable = errors.New("generation unavailable")

func listen(path string) (net.Listener, error) {
	if fi, e := os.Lstat(path); e == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, errUnavailable
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	return net.Listen("unix", path)
}

func ready(n *node.Node) bool {
	return n.LocalSnapshot().Running && tunnelsReady(n.Tunnels())
}

func tunnelsReady(ts []node.TunnelStatus) bool {
	active := false
	for i := range ts {
		if !ts[i].Enabled {
			continue
		}
		active = true
		if ts[i].State != node.TunnelStateReady || ts[i].ReadyMembers == 0 || ts[i].QuotaExceeded {
			return false
		}
	}
	return active
}

func startPanel(ctx context.Context, run func(context.Context) error, done chan<- error) context.CancelFunc {
	child, cancel := context.WithCancel(ctx)
	go func() { done <- run(child) }()
	return cancel
}

// Serve keeps the transport running when the panel and signed reporter move.
func Serve(ctx context.Context, n *node.Node, run func(context.Context) error) error {
	routes, err := compileRoutes(n.Config())
	if err != nil {
		return err
	}
	closeStats, err := publish(".meter", n.LocalSnapshot)
	if err != nil {
		return err
	}
	defer closeStats()
	l, err := listen(endpoint)
	if err != nil {
		return err
	}
	defer func() { _ = l.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()
	var cancel context.CancelFunc
	done := make(chan error, 1)
	pause := func() {
		if cancel != nil {
			cancel()
			if err := <-done; err != nil {
				slog.Warn("generation panel shutdown", "err", err)
			}
			cancel = nil
		}
	}
	defer pause()
	for {
		c, e := l.Accept()
		if e != nil {
			return ctx.Err()
		}
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		var op [1]byte
		if _, e = io.ReadFull(c, op[:]); e != nil {
			_ = c.Close()
			continue
		}
		ok := true
		switch op[0] {
		case 'o', 'O':
			go forward(ctx, n, routes, op[0], c)
			continue
		case 'a':
			if cancel == nil {
				cancel = startPanel(ctx, run, done)
			}
		case 'p':
			pause()
		case 'r':
			ok = ready(n)
		case 'i':
			ok = n.HoldIfIdle()
		case 's':
		default:
			ok = false
		}
		select {
		case err := <-done:
			if err != nil {
				_ = c.Close()
				cancel()
				return err
			}
			cancel()
			cancel = nil
			ok = false
		default:
		}
		if ok {
			_, _ = c.Write([]byte{1})
		}
		_ = c.Close()
	}
}

var traceOpens = os.Getenv("MARMOT_TRACE_OPENS") == "1"

func forward(parent context.Context, n steering.Opener, routes *routeTable, op byte, c net.Conn) {
	defer func() { _ = c.Close() }()
	r, h, err := routes.readOpen(c, op)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	started := time.Now()
	st, err := n.Open(ctx, r, h)
	cancel()
	if traceOpens && err != nil {
		slog.Warn("fleet open failed", "elapsed", time.Since(started), "proto", h.Proto, "err", err)
	}
	if err != nil {
		return
	}
	if _, err = c.Write([]byte{1}); err != nil {
		if traceOpens {
			slog.Warn("fleet open ack failed", "elapsed", time.Since(started), "err", err)
		}
		_ = st.Close()
		return
	}
	_ = c.SetDeadline(time.Time{})
	if h.Proto == core.ProtoUDP {
		done := make(chan struct{})
		go func() { pumpDatagrams(c, st); close(done) }()
		pumpDatagrams(st, c)
		<-done
		return
	}
	core.Pipe(c, st)
}

// Multipath sessions may carry UDP outside the ordered byte stream.
// Preserve datagram boundaries on both sides of the local Unix socket.
func pumpDatagrams(src, dst session.Stream) {
	defer func() { _ = src.Close() }()
	defer func() { _ = dst.Close() }()
	buf := make([]byte, frame.MaxDatagram)
	scratch := make([]byte, 2+frame.MaxDatagram)
	for {
		n, err := session.ReadDatagram(src, buf)
		if err != nil || session.WriteDatagram(dst, scratch, buf[:n]) != nil {
			return
		}
	}
}
