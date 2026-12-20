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

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/node"
	"marmot/internal/session"
	"marmot/internal/steering"
)

const endpoint = ".plane"

var errUnavailable = errors.New("generation unavailable")

func rule(c *config.Config) (steering.Rule, error) {
	if len(c.Tunnels) != 1 || len(c.Tunnels[0].Services) != 1 {
		return steering.Rule{}, errUnavailable
	}
	t := c.Tunnels[0]
	v := t.Services[0]
	if v.Kind != "port" || v.Quota != 0 || v.RateBps != 0 || !t.IsEnabled() {
		return steering.Rule{}, errUnavailable
	}
	r := steering.Rule{TunnelID: core.NodeID(t.ID), Bind: v.Bind, Port: v.Port, TargetPort: v.TargetPort, Class: core.ClassTunneled, Protos: []core.Proto{core.ProtoTCP, core.ProtoUDP}}
	for _, p := range t.Members {
		r.Peers = append(r.Peers, core.NodeID(p.PeerID))
	}
	return r, nil
}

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
	st := n.LocalSnapshot()
	if !st.Running || len(st.Peers) == 0 || len(st.Peers) != len(n.Config().Peers) {
		return false
	}
	for _, p := range st.Peers {
		if len(p.Sessions) == 0 {
			return false
		}
	}
	ts := n.Tunnels()
	return len(ts) == 1 && (len(n.Config().Peers[0].Endpoints) == 0 || ts[0].State == node.TunnelStateReady)
}

func startPanel(ctx context.Context, run func(context.Context) error, done chan<- error) context.CancelFunc {
	child, cancel := context.WithCancel(ctx)
	go func() { done <- run(child) }()
	return cancel
}

// Serve keeps the transport running when the panel and signed reporter move.
func Serve(ctx context.Context, n *node.Node, run func(context.Context) error) error {
	r, err := rule(n.Config())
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
		case 'o':
			go forward(ctx, n, r, c)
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

func forward(parent context.Context, n *node.Node, r steering.Rule, c net.Conn) {
	defer func() { _ = c.Close() }()
	h, err := frame.ReadStreamHeader(c)
	if err != nil || h.TargetPort != r.TargetPort || h.Path || !h.Dest.IsZero() || len(h.Route) != 0 {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	st, err := n.Open(ctx, r, h)
	cancel()
	if err != nil {
		return
	}
	if _, err = c.Write([]byte{1}); err != nil {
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
