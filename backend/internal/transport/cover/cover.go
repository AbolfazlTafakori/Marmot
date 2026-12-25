// Package cover is a low-entropy HTTP/1.1 NDJSON log-shipper transport
// ("HTTP-Cover"). Bytes travel as printable ASCII JSON lines inside HTTP/1.1
// chunked transfer encoding resembling Fluent-Bit / Vector telemetry streams,
// with an nginx decoy answering unmatched requests (ADR-0020).
package cover

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"marmot/internal/transport"
	"marmot/internal/transport/httpx"
	"marmot/internal/transport/tcp"
	mtls "marmot/internal/transport/tls"
)

// Name is the registered transport name.
const Name = "cover"

const (
	contentType = "application/x-ndjson"
	userAgent   = "fluent-bit/3.1.9"
	maxChunk    = 8192
	maxLine     = 32768
)

var alpn = []string{"http/1.1"}

func init() { transport.Register(Transport{}) }

// Transport is the NDJSON HTTP cover transport.
type Transport struct{}

// Name implements transport.Transport.
func (Transport) Name() string { return Name }

// Kind implements transport.Transport.
func (Transport) Kind() transport.Kind { return transport.Stream }

func coverPath(opts map[string]any) (string, error) {
	p, err := transport.StringOption(opts, "path", "/v1/logs")
	if err != nil {
		return "", err
	}
	if p == "" || p[0] != '/' {
		return "", fmt.Errorf("cover: path %q must start with /", p)
	}
	return p, nil
}

func coverTLS(opts map[string]any) (bool, error) {
	return transport.BoolOption(opts, "tls", false)
}

// Dial implements transport.Transport.
func (Transport) Dial(ctx context.Context, ep transport.Endpoint, local netip.Addr) (transport.Conn, error) {
	path, err := coverPath(ep.Options)
	if err != nil {
		return nil, err
	}
	useTLS, err := coverTLS(ep.Options)
	if err != nil {
		return nil, err
	}
	cham, err := transport.BoolOption(ep.Options, "chameleon", false)
	if err != nil {
		return nil, err
	}
	reqUA, reqCT := userAgent, contentType
	if cham {
		s := pickSkin()
		path, reqUA, reqCT = s.path, s.userAgent, s.contentType
	}
	host, err := httpx.Host(ep)
	if err != nil {
		return nil, err
	}
	raw, err := tcp.DialTCP(ctx, ep.Addr, local)
	if err != nil {
		return nil, err
	}
	var sock net.Conn = raw
	if useTLS {
		uc, err := mtls.Client(ctx, raw, ep.Options, alpn)
		if err != nil {
			_ = raw.Close()
			return nil, fmt.Errorf("cover tls %s: %w", ep.Addr, err)
		}
		sock = uc
	}

	if dl, ok := ctx.Deadline(); ok {
		_ = sock.SetDeadline(dl)
		defer func() { _ = sock.SetDeadline(time.Time{}) }()
	}
	stop := context.AfterFunc(ctx, func() { _ = sock.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	hdr := "POST " + path + " HTTP/1.1\r\n" +
		"Host: " + host + "\r\n" +
		"User-Agent: " + reqUA + "\r\n" +
		"Content-Type: " + reqCT + "\r\n" +
		"Transfer-Encoding: chunked\r\n\r\n"
	if _, err := io.WriteString(sock, hdr); err != nil {
		_ = sock.Close()
		return nil, fmt.Errorf("cover write request: %w", err)
	}

	br := bufio.NewReaderSize(sock, maxLine)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		_ = sock.Close()
		return nil, fmt.Errorf("cover read status: %w", err)
	}
	if !strings.Contains(statusLine, " 200 ") {
		_ = sock.Close()
		return nil, fmt.Errorf("cover unexpected response: %s", strings.TrimSpace(statusLine))
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			_ = sock.Close()
			return nil, fmt.Errorf("cover read headers: %w", err)
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}

	cw := httputil.NewChunkedWriter(sock)
	cr := httputil.NewChunkedReader(br)
	return newNDJSONConn(cr, cw, sock.LocalAddr(), sock.RemoteAddr(), sock.SetDeadline, func() error {
		_ = cw.Close()
		return sock.Close()
	}), nil
}

// Listen implements transport.Transport.
func (Transport) Listen(ctx context.Context, cfg transport.ListenConfig) (transport.Listener, error) {
	path, err := coverPath(cfg.Options)
	if err != nil {
		return nil, err
	}
	useTLS, err := coverTLS(cfg.Options)
	if err != nil {
		return nil, err
	}
	decoy, err := httpx.NewDecoy(cfg.Options)
	if err != nil {
		return nil, err
	}
	opts := map[string]any{"tls": useTLS}
	for k, v := range cfg.Options {
		opts[k] = v
	}
	opts["tls"] = useTLS
	cham, err := transport.BoolOption(cfg.Options, "chameleon", false)
	if err != nil {
		return nil, err
	}
	h := &handler{path: path, decoy: decoy, chameleon: cham}
	l, err := httpx.Listen(ctx, transport.ListenConfig{Addr: cfg.Addr, Options: opts}, h, alpn, false)
	if err != nil {
		return nil, err
	}
	h.l = l
	return l, nil
}

type handler struct {
	path      string
	decoy     *httpx.Decoy
	l         *httpx.Listener
	chameleon bool
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	respCT := contentType
	ok := r.Method == http.MethodPost
	if h.chameleon {
		s, matched := matchSkin(r.URL.Path, r.Header.Get("Content-Type"))
		ok = ok && matched
		respCT = s.contentType
	} else {
		ok = ok && r.URL.Path == h.path && strings.HasPrefix(r.Header.Get("Content-Type"), contentType)
	}
	if !ok {
		h.decoy.ServeHTTP(w, r)
		return
	}
	rc := http.NewResponseController(w)
	sock, rw, err := rc.Hijack()
	if err != nil {
		return
	}
	_ = sock.SetDeadline(time.Time{})

	respHdr := "HTTP/1.1 200 OK\r\n" +
		"Content-Type: " + respCT + "\r\n" +
		"Cache-Control: no-cache\r\n" +
		"Transfer-Encoding: chunked\r\n\r\n"
	if _, err := io.WriteString(sock, respHdr); err != nil {
		_ = sock.Close()
		return
	}

	cw := httputil.NewChunkedWriter(sock)
	cr := httputil.NewChunkedReader(rw.Reader)
	conn := newNDJSONConn(cr, cw, sock.LocalAddr(), sock.RemoteAddr(), sock.SetDeadline, func() error {
		_ = cw.Close()
		return sock.Close()
	})
	if !h.l.Deliver(r.Context(), conn) {
		_ = sock.Close()
	}
}

type ndjsonConn struct {
	br       *bufio.Reader
	rmu      sync.Mutex
	rem      []byte
	w        io.Writer
	wmu      sync.Mutex
	local    net.Addr
	remote   net.Addr
	deadline func(time.Time) error
	closeFn  func() error
}

func newNDJSONConn(r io.Reader, w io.Writer, local, remote net.Addr,
	deadline func(time.Time) error, closeFn func() error) *ndjsonConn {
	return &ndjsonConn{
		br:       bufio.NewReaderSize(r, maxLine),
		w:        w,
		local:    local,
		remote:   remote,
		deadline: deadline,
		closeFn:  closeFn,
	}
}

func (c *ndjsonConn) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()

	total := len(p)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	for len(p) > 0 {
		chunk := p
		if len(chunk) > maxChunk {
			chunk = p[:maxChunk]
		}
		p = p[len(chunk):]
		enc := base64.StdEncoding.EncodeToString(chunk)
		line := `{"ts":` + ts + `,"lvl":"info","svc":"edge","msg":"` + enc + "\"}\n"
		if _, err := c.w.Write([]byte(line)); err != nil {
			return 0, err
		}
	}
	return total, nil
}

func (c *ndjsonConn) Read(p []byte) (int, error) {
	c.rmu.Lock()
	defer c.rmu.Unlock()

	for len(c.rem) == 0 {
		line, err := c.br.ReadBytes('\n')
		if err != nil {
			return 0, err
		}
		data, err := extractMsg(line)
		if err != nil {
			return 0, err
		}
		c.rem = data
	}
	n := copy(p, c.rem)
	c.rem = c.rem[n:]
	return n, nil
}

func extractMsg(line []byte) ([]byte, error) {
	const needle = `"msg":"`
	i := bytes.Index(line, []byte(needle))
	if i < 0 {
		return nil, errors.New("cover: malformed ndjson line")
	}
	rest := line[i+len(needle):]
	j := bytes.IndexByte(rest, '"')
	if j < 0 {
		return nil, errors.New("cover: unterminated msg field")
	}
	if j == 0 {
		return nil, nil
	}
	dst := make([]byte, base64.StdEncoding.DecodedLen(j))
	n, err := base64.StdEncoding.Decode(dst, rest[:j])
	if err != nil {
		return nil, err
	}
	return dst[:n], nil
}

func (c *ndjsonConn) Close() error         { return c.closeFn() }
func (c *ndjsonConn) LocalAddr() net.Addr  { return c.local }
func (c *ndjsonConn) RemoteAddr() net.Addr { return c.remote }
func (c *ndjsonConn) SetDeadline(t time.Time) error {
	if c.deadline == nil {
		return nil
	}
	return c.deadline(t)
}
