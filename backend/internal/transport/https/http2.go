package https

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"marmot/internal/transport"
	"marmot/internal/transport/httpx"
)

const streamMedia = "application/vnd.marmot.stream"

type clientStream struct {
	io.Reader
	io.Writer
	close func() error
}

func (c *clientStream) Close() error { return c.close() }

// A single pre-dialed socket belongs to one lane. Do not retry POST or
// follow redirects. Cancellation during setup must not cancel an active lane.
func dialH2(ctx context.Context, sock *tls.Conn, host, path string) (transport.Conn, error) {
	var protocols http.Protocols
	protocols.SetHTTP2(true)
	tr := &http.Transport{Protocols: &protocols, DialTLSContext: httpx.NewOnceDialer(sock).DialContext, DisableCompression: true, MaxResponseHeaderBytes: 16384}
	setup, cancel := context.WithTimeout(ctx, httpx.HeaderTimeout)
	defer cancel()
	stop := context.AfterFunc(setup, func() { _ = sock.Close() })
	defer stop()
	cc, err := tr.NewClientConn(setup, "https", host)
	if err != nil {
		_ = sock.Close()
		return nil, err
	}
	reader, writer := io.Pipe()
	closeAll := sync.OnceValue(func() error {
		_ = writer.Close()
		_ = reader.Close()
		_ = sock.Close()
		return cc.Close()
	})
	u := url.URL{Scheme: "https", Host: host, Path: path}
	req, err := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodPost, u.String(), reader)
	if err != nil {
		_ = closeAll()
		return nil, err
	}
	req.Header.Set("Content-Type", streamMedia)
	resp, err := cc.RoundTrip(req)
	if err != nil {
		_ = closeAll()
		return nil, err
	}
	if !stop() || resp.ProtoMajor != 2 || resp.StatusCode != 200 || resp.Header.Get("Content-Type") != streamMedia {
		_ = closeAll()
		_ = resp.Body.Close()
		if setup.Err() != nil {
			return nil, setup.Err()
		}
		return nil, errors.New("http2: stream refused")
	}
	rw := &clientStream{Reader: resp.Body, Writer: writer, close: sync.OnceValue(func() error {
		_ = closeAll()
		return resp.Body.Close()
	})}
	return &httpx.Conn{ReadWriteCloser: rw, Local: sock.LocalAddr(), Remote: sock.RemoteAddr(), Deadline: sock.SetDeadline}, nil
}

// Keep ResponseWriter on the handler goroutine. The pipe bounds buffering
// and keeps deadlines usable after the accept loop hands off the stream.
func (h *handler) serveH2(w http.ResponseWriter, r *http.Request) {
	if r.ProtoMajor != 2 || r.Method != http.MethodPost || r.URL.Path != h.path || r.Header.Get("Content-Type") != streamMedia {
		http.NotFound(w, r)
		return
	}
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", streamMedia)
	w.WriteHeader(http.StatusOK)
	if rc.Flush() != nil {
		return
	}
	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	remote, err := net.ResolveTCPAddr("tcp", r.RemoteAddr)
	if err != nil {
		return
	}
	app, wire := net.Pipe()

	c := &httpx.Conn{ReadWriteCloser: app, Local: local, Remote: remote, Deadline: app.SetDeadline}
	if !h.listener.Deliver(r.Context(), c) {
		_ = wire.Close()
		_ = app.Close()
		return
	}
	stop := context.AfterFunc(r.Context(), func() { _ = wire.Close() })
	defer stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(wire, r.Body)
		_ = wire.Close()
	}()
	defer func() { _ = wire.Close(); _ = r.Body.Close(); <-done }()
	buf := make([]byte, 32<<10)
	for {
		n, readErr := wire.Read(buf)
		if n > 0 {
			_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
			if _, err = w.Write(buf[:n]); err != nil || rc.Flush() != nil {
				return
			}
			_ = rc.SetWriteDeadline(time.Time{})
		}
		if readErr != nil {
			return
		}
	}
}
