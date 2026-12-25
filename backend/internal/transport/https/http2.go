package https

import (
	"context"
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
func dialH2(ctx context.Context, sock net.Conn, secure bool, host, path string) (transport.Conn, error) {
	var protocols http.Protocols
	once := httpx.NewOnceDialer(sock)
	tr := &http.Transport{Protocols: &protocols, DisableCompression: true, MaxResponseHeaderBytes: 16384}
	scheme := "https"
	if secure {
		protocols.SetHTTP2(true)
		tr.DialTLSContext = once.DialContext
	} else {
		protocols.SetUnencryptedHTTP2(true)
		tr.DialContext, scheme = once.DialContext, "http"
	}
	setup, cancel := context.WithTimeout(ctx, httpx.HeaderTimeout)
	defer cancel()
	stop := context.AfterFunc(setup, func() { _ = sock.Close() })
	defer stop()
	cc, err := tr.NewClientConn(setup, scheme, host)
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
	u := url.URL{Scheme: scheme, Host: host, Path: path}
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

// Serve one full-duplex HTTP/2 stream until cancellation or local close.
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
	stream := &serverStream{body: r.Body, writer: w, rc: rc, done: make(chan struct{})}
	defer stream.finish()
	c := &httpx.Conn{ReadWriteCloser: stream, Local: local, Remote: remote, Deadline: stream.setDeadline}
	if !h.listener.Deliver(r.Context(), c) {
		return
	}
	select {
	case <-r.Context().Done():
	case <-stream.done:
	case <-h.listener.Done():
	}
}

// HTTP/2 already buffers and flow-controls each direction. Avoid another
// pipe and forwarding goroutine. Only one caller can touch the response
// writer at a time, and finish joins any pending I/O before ServeHTTP exits.
type serverStream struct {
	body            io.ReadCloser
	writer          http.ResponseWriter
	rc              *http.ResponseController
	done            chan struct{}
	closeOnce       sync.Once
	readMu, writeMu sync.Mutex
	control         sync.Mutex // serializes deadline changes and shutdown
	writing         bool
	watchdog        *time.Timer
	expires         time.Time
}

// A stalled response must not hold shutdown for the entire write budget.
// Only interrupt an active write: resetting a finished stream can discard
// the last flushed response.
func (s *serverStream) Close() error {
	s.closeOnce.Do(func() {
		s.control.Lock()
		close(s.done)
		if s.watchdog != nil {
			s.watchdog.Stop()
		}
		if s.writing {
			_ = s.rc.SetWriteDeadline(time.Now())
		}
		s.control.Unlock()
		_ = s.body.Close()
	})
	return nil
}

func (s *serverStream) finish() {
	_ = s.Close()
	s.readMu.Lock()
	s.body = nil
	s.readMu.Unlock()
	s.writeMu.Lock()
	s.writer = nil
	s.rc = nil
	s.writeMu.Unlock()
}

func (s *serverStream) closed() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *serverStream) Read(b []byte) (int, error) {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	if s.closed() {
		return 0, net.ErrClosed
	}
	return s.body.Read(b)
}

func (s *serverStream) setDeadline(t time.Time) error {
	s.control.Lock()
	defer s.control.Unlock()
	if s.closed() {
		return net.ErrClosed
	}
	if err := s.rc.SetReadDeadline(t); err != nil {
		return err
	}
	return s.rc.SetWriteDeadline(t)
}

// One lazy watchdog per lane, instead of creating and clearing HTTP/2
// timers on the server event loop for every record. A stale tick can
// only act on the current write's absolute deadline.
func (s *serverStream) checkWrite() {
	s.control.Lock()
	defer s.control.Unlock()
	if s.closed() {
		return
	}
	if !s.writing {
		s.watchdog = nil
		return
	}
	if left := time.Until(s.expires); left > 0 {
		s.watchdog.Reset(left)
		return
	}
	s.watchdog = nil
	_ = s.rc.SetWriteDeadline(time.Now())
}

func (s *serverStream) Write(b []byte) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.control.Lock()
	if s.closed() {
		s.control.Unlock()
		return 0, net.ErrClosed
	}
	s.writing = true
	const budget = 30 * time.Second
	s.expires = time.Now().Add(budget)
	if s.watchdog == nil {
		s.watchdog = time.AfterFunc(budget, s.checkWrite)
	}
	s.control.Unlock()
	n, err := s.writer.Write(b)
	if err == nil {
		err = s.rc.Flush()
	}
	s.control.Lock()
	s.writing = false
	s.control.Unlock()
	return n, err
}
