package forwarder

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/session"
	"marmot/internal/udpio"
)

// serveUDP carries one UDP flow: framed datagrams on the stream, plain
// datagrams to the target. PROXY v2 is not applied to UDP; the panels we
// target do not read it on UDP inbounds.
func (f *Forwarder) serveUDP(ctx context.Context, p *Policy, st session.Stream, target string) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "udp", target)
	if err != nil {
		f.refuse(st, frame.ReplyUnreachable)
		return
	}
	f.pumpUDP(p, st, c)
}

// pumpUDP confirms the stream and moves datagrams between st (framed) and
// c until either side ends or the flow is idle for the policy's timeout.
func (f *Forwarder) pumpUDP(p *Policy, st session.Stream, c net.Conn) {
	if _, err := st.Write([]byte{frame.ReplyOK}); err != nil {
		_ = c.Close()
		_ = st.Close()
		return
	}

	var last atomic.Int64
	touch := func() { last.Store(time.Now().UnixNano()) }
	touch()
	stop := func() {
		_ = c.Close()
		_ = st.Close()
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer stop()
		for {
			d, err := session.NextDatagram(st)
			if err != nil {
				return
			}
			touch()
			if _, err := c.Write(d); err != nil {
				return
			}
			f.bytesIn.Add(int64(len(d)))
		}
	}()

	defer wg.Wait()
	defer stop()
	// Native sends copy the payload to the session and need no scratch.
	// Only the framed fallback grows it, to the datagram it carries.
	var scratch []byte
	var sendErr error
	send := func(d []byte) error {
		touch()
		if cap(scratch) < 2+len(d) {
			scratch = make([]byte, 2+max(len(d), core.SmallBufSize-2))
		}
		if sendErr = session.WriteDatagram(st, scratch, d); sendErr == nil {
			f.bytesOut.Add(int64(len(d)))
		}
		return sendErr
	}
	read, err := datagramReader(c)
	if err != nil {
		return
	}
	idle := p.UDPIdleTimeout
	for {
		_ = c.SetReadDeadline(time.Now().Add(idle))
		if err := read(send); err != nil {
			if sendErr != nil {
				return
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() && time.Since(time.Unix(0, last.Load())) < idle {
				continue // the other direction is still active
			}
			return
		}
	}
}

// datagramReader reads c without holding a buffer between datagrams when
// it is a plain UDP socket.
func datagramReader(c net.Conn) (func(func([]byte) error) error, error) {
	if uc, ok := c.(*net.UDPConn); ok {
		r, err := udpio.NewConnReader(uc)
		if err != nil {
			return nil, err
		}
		return r.Read, nil
	}
	buf := make([]byte, frame.MaxDatagram)
	return func(fn func([]byte) error) error {
		n, err := c.Read(buf)
		if err != nil {
			return err
		}
		return fn(buf[:n])
	}, nil
}
