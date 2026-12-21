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

type workerCommand struct {
	op   byte
	conn net.Conn
}

// The supervisor serializes control RPCs, but a panel shutdown can take
// seconds. Keep accepting data while the command owner waits for shutdown.
func dispatchWorker(ctx context.Context, l net.Listener, commands chan<- workerCommand, open func(byte, net.Conn)) {
	defer close(commands)
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		var op [1]byte
		stop := context.AfterFunc(ctx, func() { _ = c.Close() })
		_, err = io.ReadFull(c, op[:])
		if !stop() || err != nil {
			_ = c.Close()
			continue
		}
		if op[0] == 'o' || op[0] == 'O' {
			go open(op[0], c)
			continue
		}
		select {
		case commands <- workerCommand{op[0], c}:
		case <-ctx.Done():
			_ = c.Close()
			return
		}
	}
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
	dispatchCtx, stopDispatch := context.WithCancel(ctx)
	stop := context.AfterFunc(dispatchCtx, func() { _ = l.Close() })
	commands := make(chan workerCommand)
	go dispatchWorker(dispatchCtx, l, commands, func(op byte, c net.Conn) { forward(ctx, n, routes, op, c) })
	defer func() {
		stopDispatch()
		if stop() {
			_ = l.Close()
		}
		for cmd := range commands {
			_ = cmd.conn.Close()
		}
	}()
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
	for cmd := range commands {
		c := cmd.conn
		ok := true
		switch cmd.op {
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
	return ctx.Err()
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
	st, err := steering.OpenTCP(ctx, n, r, h, c, nil)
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
