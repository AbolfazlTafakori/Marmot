// Package masque binds one HTTP/3 CONNECT-UDP request to one local Marmot
// datagram path. The target is fixed and is never resolved or dialed.
package masque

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
	"sync"
	"sync/atomic"
	"time"

	quic "github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	"github.com/quic-go/quic-go/quicvarint"

	"marmot/internal/transport"
	mtls "marmot/internal/transport/tls"
	"marmot/internal/transport/udp"
)

const target = "/.well-known/masque/udp/marmot.invalid/443/"
const timeout = 10 * time.Second

type carrier struct{}

func init()                          { transport.Register(carrier{}) }
func (carrier) Name() string         { return "masque" }
func (carrier) Kind() transport.Kind { return transport.Datagram }

func config() *quic.Config {
	return &quic.Config{EnableDatagrams: true, InitialPacketSize: 1240, HandshakeIdleTimeout: timeout, KeepAlivePeriod: 10 * time.Second, MaxIdleTimeout: 30 * time.Second, MaxIncomingStreams: 1}
}

type datagrams interface {
	SendDatagram([]byte) error
	ReceiveDatagram(context.Context) ([]byte, error)
}

type socket struct {
	datagrams
	qc      *quic.Conn
	remote  netip.AddrPort
	release func()
}

func (s *socket) LocalAddr() net.Addr { return s.qc.LocalAddr() }
func (s *socket) Close() error {
	_ = s.qc.CloseWithError(0, "")
	if s.release != nil {
		s.release()
	}
	return nil
}
func (s *socket) ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error) {
	for {
		d, err := s.ReceiveDatagram(s.qc.Context())
		if err != nil {
			return 0, s.remote, err
		}
		id, n, err := quicvarint.Parse(d)
		if err == nil && id == 0 && len(d) > n && len(d)-n <= 1200 && len(d)-n <= len(b) {
			return copy(b, d[n:]), s.remote, nil
		}
	}
}
func (s *socket) WriteToUDPAddrPort(b []byte, _ netip.AddrPort) (int, error) {
	// RFC 9298 context ID zero. HTTP/3 adds the request stream ID.
	if err := s.SendDatagram(append([]byte{0}, b...)); err != nil {
		return 0, err
	}
	return len(b), nil
}

func path(qc *quic.Conn, stream datagrams, release func()) transport.Conn {
	peer := qc.RemoteAddr().(*net.UDPAddr).AddrPort()
	return udp.NewPacedPacketPath(&socket{stream, qc, peer, release}, peer)
}

func (carrier) Dial(ctx context.Context, ep transport.Endpoint, local netip.Addr) (transport.Conn, error) {
	name, err := transport.StringOption(ep.Options, "sni", ep.Addr.Addr().String())
	if err != nil || name == "" {
		return nil, errors.New("masque: invalid server name")
	}
	conf := &tls.Config{ServerName: name, MinVersion: tls.VersionTLS13, NextProtos: []string{http3.NextProtoH3}}
	ca, err := transport.StringOption(ep.Options, "ca_pem", "")
	if err != nil {
		return nil, err
	}
	if ca != "" {
		conf.RootCAs = x509.NewCertPool()
		if !conf.RootCAs.AppendCertsFromPEM([]byte(ca)) {
			return nil, errors.New("masque: invalid CA")
		}
	}
	return DialTLS(ctx, ep.Addr, local, conf, name)
}

// DialTLS carries datagrams using caller-provided peer authentication.
func DialTLS(ctx context.Context, addr netip.AddrPort, local netip.Addr, conf *tls.Config, name string) (transport.Conn, error) {
	conf = conf.Clone()
	conf.MinVersion = tls.VersionTLS13
	conf.NextProtos = []string{http3.NextProtoH3}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	bind := ":0"
	if local.IsValid() {
		bind = netip.AddrPortFrom(local, 0).String()
	}
	lc := net.ListenConfig{Control: transport.FreebindControl}
	pc, err := lc.ListenPacket(ctx, "udp", bind)
	if err != nil {
		return nil, err
	}
	tr := &quic.Transport{Conn: pc}
	release := func() { _ = tr.Close(); _ = pc.Close() }
	qc, err := tr.Dial(ctx, net.UDPAddrFromAddrPort(addr), conf, config())
	if err != nil {
		release()
		return nil, err
	}
	stream, err := connect(ctx, qc, net.JoinHostPort(name, fmt.Sprint(addr.Port())))
	if err != nil {
		_ = qc.CloseWithError(0, "")
		release()
		return nil, err
	}
	return path(qc, stream, func() { _ = stream.body.Close(); release() }), nil
}

// The response owns the CONNECT stream until the datagram path closes.
type connectedStream struct {
	*http3.RequestStream
	body io.Closer
}

func connect(ctx context.Context, qc *quic.Conn, host string) (*connectedStream, error) {
	client := (&http3.Transport{EnableDatagrams: true}).NewClientConn(qc)
	select {
	case <-client.ReceivedSettings():
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-qc.Context().Done():
		return nil, context.Cause(qc.Context())
	}
	settings := client.Settings()
	if settings == nil || !settings.EnableExtendedConnect || !settings.EnableDatagrams {
		return nil, errors.New("masque: CONNECT-UDP unavailable")
	}
	st, err := client.OpenRequestStream(ctx)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { st.CancelRead(0); st.CancelWrite(0) })
	defer stop()
	req := &http.Request{Method: http.MethodConnect, Proto: "connect-udp", Host: host, URL: &url.URL{Scheme: "https", Host: host, Path: target}, Header: http.Header{"Capsule-Protocol": {"?1"}}}
	if err := st.SendRequestHeader(req); err != nil {
		return nil, err
	}
	resp, err := st.ReadResponse()
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Capsule-Protocol") != "?1" {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("masque: CONNECT-UDP rejected (%d)", resp.StatusCode)
	}
	return &connectedStream{st, resp.Body}, nil
}

type listener struct {
	ln      *quic.Listener
	ready   chan transport.Conn
	done    chan struct{}
	once    sync.Once
	stopped chan struct{}
}

func (carrier) Listen(ctx context.Context, cfg transport.ListenConfig) (transport.Listener, error) {
	for _, key := range []string{"cert_file", "key_file"} {
		v, err := transport.StringOption(cfg.Options, key, "")
		if err != nil || v == "" {
			return nil, fmt.Errorf("masque: %s required", key)
		}
	}
	conf, err := mtls.ServerConfig(cfg.Options, []string{http3.NextProtoH3})
	if err != nil {
		return nil, err
	}
	return ListenTLS(ctx, cfg.Addr, conf)
}

// ListenTLS accepts CONNECT-UDP with a dedicated TLS policy.
func ListenTLS(ctx context.Context, addr netip.AddrPort, conf *tls.Config) (transport.Listener, error) {
	conf = conf.Clone()
	conf.NextProtos = []string{http3.NextProtoH3}
	conf.MinVersion = tls.VersionTLS13
	var lc net.ListenConfig
	pc, err := lc.ListenPacket(ctx, "udp", addr.String())
	if err != nil {
		return nil, err
	}
	tr := &quic.Transport{Conn: pc}
	ln, err := tr.Listen(conf, config())
	if err != nil {
		_ = tr.Close()
		_ = pc.Close()
		return nil, err
	}
	l := &listener{ln: ln, ready: make(chan transport.Conn), done: make(chan struct{}), stopped: make(chan struct{})}
	go l.run(context.WithoutCancel(ctx), tr, pc)
	return l, nil
}
func (l *listener) Addr() net.Addr { return l.ln.Addr() }
func (l *listener) Accept() (transport.Conn, error) {
	select {
	case c := <-l.ready:
		return c, nil
	case <-l.stopped:
		return nil, net.ErrClosed
	}
}
func (l *listener) Close() error {
	l.once.Do(func() { close(l.done); _ = l.ln.Close(); <-l.stopped })
	return nil
}

func (l *listener) run(ctx context.Context, tr *quic.Transport, pc net.PacketConn) {
	var active sync.WaitGroup
	pending := make(chan struct{}, 256)
	for {
		qc, err := l.ln.Accept(ctx)
		if err != nil {
			break
		}
		select {
		case pending <- struct{}{}:
		default:
			_ = qc.CloseWithError(0, "")
			continue
		}
		active.Add(1)
		go func() {
			defer active.Done()
			free := sync.OnceFunc(func() { <-pending })
			defer free()
			l.serve(qc, free)
		}()
	}
	close(l.stopped)
	active.Wait()
	_ = tr.Close()
	_ = pc.Close()
}

func (l *listener) serve(qc *quic.Conn, free func()) {
	defer func() { _ = qc.CloseWithError(0, "") }()
	timer := time.AfterFunc(timeout, func() { _ = qc.CloseWithError(0, "") })
	defer timer.Stop()
	var used atomic.Bool
	srv := http3.Server{EnableDatagrams: true, MaxHeaderBytes: 16384, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Proto != "connect-udp" || r.URL.RequestURI() != target || r.Header.Get("Capsule-Protocol") != "?1" || !used.CompareAndSwap(false, true) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		settings := w.(http3.Settingser)
		select {
		case <-settings.ReceivedSettings():
		case <-l.done:
			return
		case <-r.Context().Done():
			return
		}
		if peer := settings.Settings(); peer == nil || !peer.EnableDatagrams {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Capsule-Protocol", "?1")
		w.WriteHeader(http.StatusOK)
		st := w.(http3.HTTPStreamer).HTTPStream()
		c := path(qc, st, nil)
		select {
		case l.ready <- c:
			timer.Stop()
			free()
		case <-l.done:
			_ = c.Close()
		case <-qc.Context().Done():
			_ = c.Close()
		}
	})}
	_ = srv.ServeQUICConn(qc)
}
