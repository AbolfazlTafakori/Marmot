// Package https carries one ordered Marmot stream in an authenticated
// HTTP/1.1 Upgrade or HTTP/2 POST exchange. It never forwards arbitrary proxy requests.
package https

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"marmot/internal/transport"
	"marmot/internal/transport/httpx"
	"marmot/internal/transport/tcp"
)

// Name identifies this transport in endpoint configuration.
const Name = "https"
const protocol = "marmot/1"

// Transport creates ordered streams for authenticated Marmot sessions.
type Transport struct{ h2 bool }

func init() { transport.Register(Transport{}); transport.Register(Transport{h2: true}) }

// Name returns the registered identifier.
func (carrier Transport) Name() string {
	if carrier.h2 {
		return "http2"
	}
	return Name
}
func (carrier Transport) alpn() string {
	if carrier.h2 {
		return "h2"
	}
	return "http/1.1"
}

// Kind reports the underlying TCP socket family.
func (Transport) Kind() transport.Kind { return transport.Stream }

func pathFor(opts map[string]any) (string, error) {
	path, err := transport.StringOption(opts, "path", "/marmot")
	if err != nil || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#\\ \r\n") {
		return "", errors.New("https: invalid path")
	}
	return path, nil
}

// secureFor reports whether this carrier runs over TLS. Only http2 may run
// in the clear (h2c); plain HTTP/1.1 (https) always uses TLS.
func (carrier Transport) secureFor(opts map[string]any) (bool, error) {
	useTLS, err := httpx.UseTLS(opts)
	if err != nil {
		return false, err
	}
	if !useTLS && !carrier.h2 {
		return false, errors.New("https: TLS required (use http2 for cleartext h2c)")
	}
	return useTLS, nil
}

// Dial opens a stream using the requested source address.
func (carrier Transport) Dial(ctx context.Context, ep transport.Endpoint, local netip.Addr) (transport.Conn, error) {
	path, err := pathFor(ep.Options)
	if err != nil {
		return nil, err
	}
	secure, err := carrier.secureFor(ep.Options)
	if err != nil {
		return nil, err
	}
	name, err := transport.StringOption(ep.Options, "sni", ep.Addr.Addr().String())
	if err != nil || name == "" {
		return nil, errors.New("https: invalid TLS server name")
	}
	// Domain fronting: the TLS SNI (name) is the front shown to the network,
	// while the HTTP authority (host) names the covert origin the front
	// routes to. host defaults to the SNI when unset (no fronting).
	front, err := transport.StringOption(ep.Options, "host", "")
	if err != nil {
		return nil, err
	}
	authority := name
	if front != "" {
		authority = front
	}
	host := net.JoinHostPort(authority, fmt.Sprint(ep.Addr.Port()))
	if !secure { // h2c: cleartext HTTP/2 over plain TCP
		raw, err := tcp.DialTCP(ctx, ep.Addr, local)
		if err != nil {
			return nil, err
		}
		return dialH2(ctx, raw, false, host, path)
	}
	cfg := &tls.Config{ServerName: name, MinVersion: tls.VersionTLS12, NextProtos: []string{carrier.alpn()}}
	ca, err := transport.StringOption(ep.Options, "ca_pem", "")
	if err != nil {
		return nil, err
	}
	if ca != "" {
		cfg.RootCAs = x509.NewCertPool()
		if !cfg.RootCAs.AppendCertsFromPEM([]byte(ca)) {
			return nil, errors.New("https: invalid CA certificate")
		}
	}
	raw, err := tcp.DialTCP(ctx, ep.Addr, local)
	if err != nil {
		return nil, err
	}
	sock := tls.Client(raw, cfg)
	if err = sock.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("https: TLS: %w", err)
	}
	if carrier.h2 {
		if sock.ConnectionState().NegotiatedProtocol != "h2" {
			_ = sock.Close()
			return nil, errors.New("http2: ALPN negotiation failed")
		}
		return dialH2(ctx, sock, true, host, path)
	}
	once := httpx.NewOnceDialer(sock)
	tr := &http.Transport{DialTLSContext: once.DialContext, MaxResponseHeaderBytes: 16384, ResponseHeaderTimeout: httpx.HeaderTimeout, DisableCompression: true}
	defer tr.CloseIdleConnections()
	u := url.URL{Scheme: "https", Host: ep.Addr.String(), Path: path}
	// The dial deadline covers response headers only. A successful upgrade
	// belongs to the session, independent of the short-lived dial context.
	req, err := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodGet, u.String(), nil)
	if err != nil {
		_ = sock.Close()
		return nil, err
	}
	req.Host = net.JoinHostPort(authority, fmt.Sprint(ep.Addr.Port()))
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", protocol)
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	resp, err := tr.RoundTrip(req)
	stopped := stop()
	if err != nil {
		_ = sock.Close()
		return nil, err
	}
	rw, ok := resp.Body.(io.ReadWriteCloser)
	if !stopped || !ok || resp.StatusCode != http.StatusSwitchingProtocols || !strings.EqualFold(resp.Header.Get("Upgrade"), protocol) {
		_ = sock.Close()
		_ = resp.Body.Close()
		if !stopped {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("https: upgrade rejected (%d)", resp.StatusCode)
	}
	return &httpx.Conn{ReadWriteCloser: rw, Local: sock.LocalAddr(), Remote: sock.RemoteAddr(), Deadline: sock.SetDeadline}, nil
}

// Listen creates a listener on the configured local address.
func (carrier Transport) Listen(ctx context.Context, cfg transport.ListenConfig) (transport.Listener, error) {
	path, err := pathFor(cfg.Options)
	if err != nil {
		return nil, err
	}
	secure, err := carrier.secureFor(cfg.Options)
	if err != nil {
		return nil, err
	}
	if secure {
		for _, key := range []string{"cert_file", "key_file"} {
			if v, e := transport.StringOption(cfg.Options, key, ""); e != nil || v == "" {
				return nil, fmt.Errorf("https: missing %s", key)
			}
		}
	}
	h := &handler{h2: carrier.h2, path: path, ready: make(chan struct{})}
	l, err := httpx.Listen(ctx, cfg, h, []string{carrier.alpn()}, carrier.h2)
	if err != nil {
		return nil, err
	}
	h.listener = l
	close(h.ready)
	return l, nil
}

type handler struct {
	h2       bool
	path     string
	ready    chan struct{}
	listener *httpx.Listener
}

// onServeAuthority, when non-nil, reports the HTTP authority a peer sent.
// It is nil in production and set only by tests, to observe domain fronting
// at the wire. It never changes serving behaviour.
var onServeAuthority func(string)

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	<-h.ready
	if onServeAuthority != nil {
		onServeAuthority(r.Host)
	}
	if h.h2 {
		h.serveH2(w, r)
		return
	}
	if r.Method != http.MethodGet || r.URL.Path != h.path || r.ContentLength != 0 || !strings.EqualFold(r.Header.Get("Upgrade"), protocol) || !strings.EqualFold(r.Header.Get("Connection"), "Upgrade") {
		http.Error(w, "Marmot upgrade required", http.StatusUpgradeRequired)
		return
	}
	c, b, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	// No request payload or pipelined HTTP is allowed before switching.
	if b.Reader.Buffered() > 0 {
		_ = c.Close()
		return
	}
	_ = c.SetWriteDeadline(time.Now().Add(httpx.HeaderTimeout))
	if _, err = io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: "+protocol+"\r\n\r\n"); err != nil {
		_ = c.Close()
		return
	}
	_ = c.SetDeadline(time.Time{})
	if !h.listener.Deliver(r.Context(), c) {
		_ = c.Close()
	}
}
