package native

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"marmot/internal/serviceprofile"
	"marmot/internal/transport/masque"
	"marmot/internal/tun"
)

// RunTunnel keeps the interface and its routes stable across outer reconnects.
// ready means the device and listener are installed, not that a peer is up.
func RunTunnel(ctx context.Context, p serviceprofile.Profile, cert, key, pin string, ready func()) error {
	if err := p.Validate("marmot-tun@local"); err != nil {
		return err
	}
	cfg, err := credentials(cert, key, pin)
	if err != nil {
		return err
	}
	local, peer := netip.MustParseAddr(p.Local), netip.MustParseAddr(p.Peer)
	routes, err := tun.ParseRoutes(local, peer, p.Near, p.Far)
	if err != nil {
		return err
	}
	connect, listener, err := connector(ctx, p, cfg)
	if err != nil {
		return err
	}
	if listener != nil {
		defer func() { _ = listener.Close() }()
		cancel := context.AfterFunc(ctx, func() { _ = listener.Close() })
		defer cancel()
	}
	dev, err := tun.OpenRoutes(p.Device, local, peer, p.MTU, routes)
	if err != nil {
		return err
	}
	defer func() { _ = dev.Close() }()
	ready()
	for ctx.Err() == nil {
		link, err := connect()
		if err == nil {
			queue, e := duplicate(dev)
			if e != nil {
				_ = link.Close()
				return e
			}
			if p.Mode == "direct-masque" {
				packets, ok := link.(tun.PacketLink)
				if !ok {
					_ = link.Close()
					_ = queue.Close()
					return errors.New("MASQUE missing datagram support")
				}
				err = tun.BridgePackets(ctx, queue, packets, local, peer, p.MTU, routes)
			} else {
				err = tun.BridgeRoutes(ctx, queue, link, local, peer, p.MTU, routes)
			}
		}
		if errors.Is(err, unix.ENODEV) {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
	return nil
}

// Bridge owns its queue descriptor and closes it to interrupt blocked reads.
// Retain the original descriptor until shutdown. Never change O_NONBLOCK.
func duplicate(f *os.File) (*os.File, error) {
	raw, err := f.SyscallConn()
	if err != nil {
		return nil, err
	}
	var fd int
	var dupErr error
	if err := raw.Control(func(n uintptr) { fd, dupErr = unix.FcntlInt(n, unix.F_DUPFD_CLOEXEC, 0) }); err != nil {
		return nil, err
	}
	if dupErr != nil {
		return nil, dupErr
	}
	return os.NewFile(uintptr(fd), f.Name()), nil
}

type connectFunc func() (io.ReadWriteCloser, error)

func connector(ctx context.Context, p serviceprofile.Profile, cfg *tls.Config) (connectFunc, io.Closer, error) {
	ep := netip.MustParseAddrPort(p.Addr)
	server := p.Role == "server"
	if p.Mode == "direct-masque" {
		if server {
			l, err := masque.ListenTLS(ctx, ep, cfg)
			if err != nil {
				return nil, nil, err
			}
			return func() (io.ReadWriteCloser, error) { return l.Accept() }, l, nil
		}
		return func() (io.ReadWriteCloser, error) {
			attempt, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			return masque.DialTLS(attempt, ep, netip.Addr{}, cfg, ep.Addr().String())
		}, nil, nil
	}
	// The exit (TUN server) listens by default; a reverse link flips who
	// dials, so an exit behind NAT can reach a listening entry. The TLS
	// role stays with the TUN role, so certificate pinning is unchanged.
	listens := server != p.Reverse
	var listener net.Listener
	if listens {
		var lc net.ListenConfig
		l, err := lc.Listen(ctx, "tcp", ep.String())
		if err != nil {
			return nil, nil, err
		}
		listener = l
	}
	return func() (io.ReadWriteCloser, error) {
		var c net.Conn
		var err error
		if listens {
			c, err = listener.Accept()
		} else {
			d := net.Dialer{Timeout: 5 * time.Second}
			c, err = d.DialContext(ctx, "tcp", ep.String())
		}
		if err != nil {
			return nil, err
		}
		var secure *tls.Conn
		if server {
			secure = tls.Server(c, cfg)
		} else {
			secure = tls.Client(c, cfg)
		}
		deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := secure.HandshakeContext(deadline); err != nil {
			_ = c.Close()
			return nil, err
		}
		if p.Mode == "direct-ws" {
			host := p.ServerName
			if host == "" {
				host = ep.Addr().String()
			}
			path := "/"
			if p.Path != "" {
				path = p.Path
			}
			ws, err := newWSConn(secure, !listens, host, path)
			if err != nil {
				_ = c.Close()
				return nil, err
			}
			return ws, nil
		}
		return secure, nil
	}, listener, nil
}

func credentials(cert, key, pin string) (*tls.Config, error) {
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(pin)
	if err != nil {
		return nil, err
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("expected one peer certificate")
	}
	peer, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	if bytes.Equal(pair.Certificate[0], peer.Raw) {
		return nil, errors.New("distinct peer certificate required")
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAnyClientCert,
		InsecureSkipVerify: true, //nolint:gosec // Exact leaf pin and validity checked in VerifyConnection for both roles.
		VerifyConnection: func(cs tls.ConnectionState) error {
			now := time.Now()
			if len(cs.PeerCertificates) == 0 || !bytes.Equal(cs.PeerCertificates[0].Raw, peer.Raw) || now.Before(peer.NotBefore) || now.After(peer.NotAfter) {
				return errors.New("unexpected or expired peer certificate")
			}
			return nil
		}}, nil
}
