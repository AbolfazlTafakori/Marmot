// This file adds the "tide" transport: HTTP-Cover split across two
// connections so each looks like a one-way stream — a log shipper that only
// uploads and a config watcher that only downloads (ADR-0020). Both carry
// the same request id so the server pairs them into one tunnel. The bytes
// are the NDJSON of HTTP-Cover; only the topology differs.
package cover

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"strings"
	"sync"
	"time"

	"marmot/internal/transport"
	"marmot/internal/transport/httpx"
	"marmot/internal/transport/tcp"
	mtls "marmot/internal/transport/tls"
)

// TideName is the registered name of the split-direction cover transport.
const TideName = "tide"

const (
	tideUpload = "/v1/logs/bulk"    // the client's upload connection (POST)
	tideWatch  = "/v1/config/watch" // the client's download connection (GET)
	tideHeader = "X-Request-Id"
)

func init() { transport.Register(TideTransport{}) }

// TideTransport is HTTP-Cover with the two directions on separate connections.
type TideTransport struct{}

// Name implements transport.Transport.
func (TideTransport) Name() string { return TideName }

// Kind implements transport.Transport.
func (TideTransport) Kind() transport.Kind { return transport.Stream }

// Dial opens the upload and download connections and pairs them.
func (TideTransport) Dial(ctx context.Context, ep transport.Endpoint, local netip.Addr) (transport.Conn, error) {
	useTLS, err := coverTLS(ep.Options)
	if err != nil {
		return nil, err
	}
	host, err := httpx.Host(ep)
	if err != nil {
		return nil, err
	}
	var idb [8]byte
	if _, err := rand.Read(idb[:]); err != nil {
		return nil, err
	}
	id := hex.EncodeToString(idb[:])

	open := func(method, path string) (net.Conn, *bufio.Reader, error) {
		raw, err := tcp.DialTCP(ctx, ep.Addr, local)
		if err != nil {
			return nil, nil, err
		}
		var sock net.Conn = raw
		if useTLS {
			uc, err := mtls.Client(ctx, raw, ep.Options, alpn)
			if err != nil {
				_ = raw.Close()
				return nil, nil, fmt.Errorf("tide tls %s: %w", ep.Addr, err)
			}
			sock = uc
		}
		if dl, ok := ctx.Deadline(); ok {
			_ = sock.SetDeadline(dl)
		}
		req := method + " " + path + " HTTP/1.1\r\nHost: " + host + "\r\nUser-Agent: " + userAgent + "\r\n" +
			tideHeader + ": " + id + "\r\nContent-Type: " + contentType + "\r\nTransfer-Encoding: chunked\r\n\r\n"
		if _, err := io.WriteString(sock, req); err != nil {
			_ = sock.Close()
			return nil, nil, err
		}
		br := bufio.NewReaderSize(sock, maxLine)
		if err := readResponse(br); err != nil {
			_ = sock.Close()
			return nil, nil, err
		}
		_ = sock.SetDeadline(time.Time{})
		return sock, br, nil
	}

	up, _, err := open(http.MethodPost, tideUpload) // only writes
	if err != nil {
		return nil, fmt.Errorf("tide upload: %w", err)
	}
	down, downBR, err := open(http.MethodGet, tideWatch) // only reads
	if err != nil {
		_ = up.Close()
		return nil, fmt.Errorf("tide download: %w", err)
	}
	cw := httputil.NewChunkedWriter(up)
	cr := httputil.NewChunkedReader(downBR)
	var once sync.Once
	closeBoth := func() error {
		var e error
		once.Do(func() { _ = cw.Close(); e = errors.Join(up.Close(), down.Close()) })
		return e
	}
	return newNDJSONConn(cr, cw, up.LocalAddr(), up.RemoteAddr(), func(t time.Time) error {
		return errors.Join(up.SetDeadline(t), down.SetDeadline(t))
	}, closeBoth), nil
}

func readResponse(br *bufio.Reader) error {
	status, err := br.ReadString('\n')
	if err != nil {
		return err
	}
	if !strings.Contains(status, " 200 ") {
		return fmt.Errorf("tide: response %s", strings.TrimSpace(status))
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return err
		}
		if line == "\r\n" || line == "\n" {
			return nil
		}
	}
}

// Listen pairs an upload and a download request with the same id.
func (TideTransport) Listen(ctx context.Context, cfg transport.ListenConfig) (transport.Listener, error) {
	useTLS, err := coverTLS(cfg.Options)
	if err != nil {
		return nil, err
	}
	decoy, err := httpx.NewDecoy(cfg.Options)
	if err != nil {
		return nil, err
	}
	opts := map[string]any{}
	for k, v := range cfg.Options {
		opts[k] = v
	}
	opts["tls"] = useTLS
	h := &tideHandler{decoy: decoy, pending: map[string]*tidePair{}}
	l, err := httpx.Listen(ctx, transport.ListenConfig{Addr: cfg.Addr, Options: opts}, h, alpn, false)
	if err != nil {
		return nil, err
	}
	h.l = l
	return l, nil
}

type tideHandler struct {
	decoy   *httpx.Decoy
	l       *httpx.Listener
	mu      sync.Mutex
	pending map[string]*tidePair
}

// tidePair holds the two halves of one tunnel until both have arrived.
type tidePair struct {
	readFrom io.Reader // the POST body: what the client uploads
	writeTo  io.Writer // the GET response: what the server sends down
	up, down net.Conn
	have     int // bit 1 upload, bit 2 download
	ready    chan struct{}
	gone     chan struct{}
}

func (h *tideHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := r.Header.Get(tideHeader)
	upload := r.Method == http.MethodPost && r.URL.Path == tideUpload
	download := r.Method == http.MethodGet && r.URL.Path == tideWatch
	if id == "" || (!upload && !download) {
		h.decoy.ServeHTTP(w, r)
		return
	}
	sock, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	_ = sock.SetDeadline(time.Time{})
	if _, err := io.WriteString(sock, "HTTP/1.1 200 OK\r\nContent-Type: "+contentType+"\r\nCache-Control: no-cache\r\nTransfer-Encoding: chunked\r\n\r\n"); err != nil {
		_ = sock.Close()
		return
	}
	p, ok := h.join(id, upload, sock, rw.Reader)
	if !ok { // this half is already there: never pair one tunnel twice
		_ = sock.Close()
		return
	}
	// Wait for the other half, then serve one tunnel from both sockets.
	select {
	case <-p.ready:
	case <-time.After(30 * time.Second):
		h.drop(id)
		_ = sock.Close()
		return
	case <-h.l.Done():
		_ = sock.Close()
		return
	}
	if upload { // one goroutine assembles and delivers; the other just waits
		closePair := sync.OnceValue(func() error {
			close(p.gone)
			return errors.Join(p.up.Close(), p.down.Close())
		})
		conn := newNDJSONConn(p.readFrom, p.writeTo, p.up.LocalAddr(), p.up.RemoteAddr(),
			func(t time.Time) error { return errors.Join(p.up.SetDeadline(t), p.down.SetDeadline(t)) },
			closePair)
		if !h.l.Deliver(r.Context(), conn) {
			_ = conn.Close()
			return
		}
	}
	<-p.gone // hold both requests open for the tunnel's life
}

// join records one half of the tunnel named id, and closes ready once both
// are there. It refuses a half the pair already has.
func (h *tideHandler) join(id string, upload bool, sock net.Conn, body io.Reader) (*tidePair, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.pending[id]
	if p == nil {
		p = &tidePair{ready: make(chan struct{}), gone: make(chan struct{})}
		h.pending[id] = p
	}
	bit := 2
	if upload {
		bit = 1
	}
	if p.have&bit != 0 {
		return nil, false
	}
	if upload {
		p.readFrom, p.up = httputil.NewChunkedReader(body), sock
	} else {
		p.writeTo, p.down = httputil.NewChunkedWriter(sock), sock
	}
	if p.have |= bit; p.have == 3 {
		delete(h.pending, id)
		close(p.ready)
	}
	return p, true
}

func (h *tideHandler) drop(id string) {
	h.mu.Lock()
	delete(h.pending, id)
	h.mu.Unlock()
}
