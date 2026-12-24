// Package ssh carries the session inside an SSH connection (ADR-0025). Like
// TLS in the tls transport, SSH here is what the network sees, not what
// authenticates the peer: the Noise handshake inside does that against a
// pinned key, so the client accepts any host key and the server any client.
package ssh

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"marmot/internal/transport"
	"marmot/internal/transport/tcp"
)

// Name is the registered transport name.
const Name = "ssh"

const (
	handshakeTimeout = 10 * time.Second
	maxPending       = 256
	channelType      = "session"
	defaultVersion   = "SSH-2.0-OpenSSH_9.6p1 Ubuntu-3ubuntu13.14"
)

func init() { transport.Register(Transport{}) }

// Transport is SSH over TCP.
//
// Endpoint options: user (default "root"), version (the identification
// string). Listen options: key_file (an OpenSSH private host key; default a
// new key per start), version.
type Transport struct{}

// Name implements transport.Transport.
func (Transport) Name() string { return Name }

// Kind implements transport.Transport.
func (Transport) Kind() transport.Kind { return transport.Stream }

// Dial implements transport.Transport.
func (Transport) Dial(ctx context.Context, ep transport.Endpoint, local netip.Addr) (transport.Conn, error) {
	user, err := transport.StringOption(ep.Options, "user", "root")
	if err != nil {
		return nil, err
	}
	version, err := transport.StringOption(ep.Options, "version", defaultVersion)
	if err != nil {
		return nil, err
	}
	raw, err := tcp.DialTCP(ctx, ep.Addr, local)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()
	sc, chans, reqs, err := ssh.NewClientConn(raw, ep.Addr.String(), &ssh.ClientConfig{User: user, ClientVersion: version,
		HostKeyCallback: ssh.InsecureIgnoreHostKey()}) //nolint:gosec // See the package comment: Noise authenticates the peer.
	if err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("ssh handshake %s: %w", ep.Addr, err)
	}
	go ssh.DiscardRequests(reqs)
	go rejectAll(chans)
	ch, creqs, err := sc.OpenChannel(channelType, nil)
	if err != nil {
		_ = sc.Close()
		return nil, fmt.Errorf("ssh channel %s: %w", ep.Addr, err)
	}
	go ssh.DiscardRequests(creqs)
	if !stop() {
		_ = sc.Close()
		return nil, ctx.Err()
	}
	return &conn{Channel: ch, sc: sc, raw: raw}, nil
}

func rejectAll(chans <-chan ssh.NewChannel) {
	for c := range chans {
		_ = c.Reject(ssh.Prohibited, "")
	}
}

// Listen implements transport.Transport.
func (Transport) Listen(ctx context.Context, cfg transport.ListenConfig) (transport.Listener, error) {
	version, err := transport.StringOption(cfg.Options, "version", defaultVersion)
	if err != nil {
		return nil, err
	}
	key, err := hostKey(cfg.Options)
	if err != nil {
		return nil, err
	}
	sc := &ssh.ServerConfig{NoClientAuth: true, ServerVersion: version}
	sc.AddHostKey(key)
	tl, err := tcp.ListenTCP(ctx, cfg.Addr)
	if err != nil {
		return nil, err
	}
	l := &listener{tl: tl, conf: sc, accept: make(chan *conn), done: make(chan struct{}), sem: make(chan struct{}, maxPending)}
	l.wg.Add(1)
	go l.acceptLoop()
	return l, nil
}

func hostKey(opts map[string]any) (ssh.Signer, error) {
	file, err := transport.StringOption(opts, "key_file", "")
	if err != nil {
		return nil, err
	}
	if file != "" {
		pem, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		return ssh.ParsePrivateKey(pem)
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(key)
}

type listener struct {
	tl     *net.TCPListener
	conf   *ssh.ServerConfig
	accept chan *conn
	done   chan struct{}
	sem    chan struct{}
	once   sync.Once
	wg     sync.WaitGroup
}

func (l *listener) acceptLoop() {
	defer l.wg.Done()
	for {
		raw, err := l.tl.AcceptTCP()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(50 * time.Millisecond) // e.g. out of descriptors
			continue
		}
		select {
		case l.sem <- struct{}{}:
		default:
			_ = raw.Close()
			continue
		}
		l.wg.Add(1)
		go func() {
			defer l.wg.Done()
			c := l.handshake(raw)
			<-l.sem
			if c == nil {
				return
			}
			select {
			case l.accept <- c:
			case <-l.done:
				_ = c.Close()
			}
		}()
	}
}

// handshake returns nil unless the client opens its channel in time.
func (l *listener) handshake(raw *net.TCPConn) *conn {
	_ = raw.SetNoDelay(true)
	timer := time.AfterFunc(handshakeTimeout, func() { _ = raw.Close() })
	defer timer.Stop()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-l.done:
			_ = raw.Close()
		case <-stop:
		}
	}()
	sc, chans, reqs, err := ssh.NewServerConn(raw, l.conf)
	if err != nil {
		_ = raw.Close()
		return nil
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != channelType {
			_ = nc.Reject(ssh.UnknownChannelType, "")
			continue
		}
		ch, creqs, err := nc.Accept()
		if err != nil {
			break
		}
		go ssh.DiscardRequests(creqs)
		go rejectAll(chans)
		return &conn{Channel: ch, sc: sc, raw: raw}
	}
	_ = sc.Close()
	return nil
}

// Accept implements transport.Listener.
func (l *listener) Accept() (transport.Conn, error) {
	select {
	case c := <-l.accept:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Close implements transport.Listener.
func (l *listener) Close() error {
	var err error
	l.once.Do(func() {
		close(l.done)
		err = l.tl.Close()
	})
	l.wg.Wait()
	return err
}

// Addr implements transport.Listener.
func (l *listener) Addr() net.Addr { return l.tl.Addr() }

// conn is the one channel of an SSH connection.
type conn struct {
	ssh.Channel
	sc  ssh.Conn
	raw *net.TCPConn
}

func (c *conn) LocalAddr() net.Addr  { return c.raw.LocalAddr() }
func (c *conn) RemoteAddr() net.Addr { return c.raw.RemoteAddr() }

// SetDeadline bounds the whole connection, which has one user.
func (c *conn) SetDeadline(t time.Time) error { return c.raw.SetDeadline(t) }

// Close ends the connection, not only the channel.
func (c *conn) Close() error { return c.sc.Close() }
