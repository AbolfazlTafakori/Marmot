package shabdiz

import (
	"context"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"marmot/internal/serviceprofile"
	"marmot/internal/socketbuf"
)

// Run owns one managed profile. Ready signals successful local setup,
// not connectivity to the peer. Remote failures start a fresh generation.
func Run(ctx context.Context, name string, p serviceprofile.Profile, ready func()) error {
	if err := p.Validate(name); err != nil {
		return err
	}
	root, err := os.OpenRoot(serviceprofile.Credentials(name))
	if err != nil {
		return err
	}
	id, err := readIdentity(root)
	_ = root.Close()
	if err != nil {
		return err
	}
	return serve(ctx, p, id, ready)
}

func serve(ctx context.Context, p serviceprofile.Profile, id identity, ready func()) error {
	network := strings.TrimPrefix(p.Mode, "shabdiz-")
	target, err := net.ResolveUDPAddr("udp", p.Peer)
	if err != nil {
		return err
	}
	client := p.Role == "client"
	var entry, outer *net.UDPConn
	var listener net.Listener
	if !client {
		entry, err = net.ListenUDP("udp", target)
		if err != nil {
			return err
		}
		socketbuf.TuneReceive(entry, true)
		defer func() { _ = entry.Close() }()
		if network == "tcp" {
			listener, err = net.Listen(network, p.Addr)
			if err != nil {
				return err
			}
			defer func() { _ = listener.Close() }()
			stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
			defer stop()
		} else {
			addr, err := net.ResolveUDPAddr(network, p.Addr)
			if err != nil {
				return err
			}
			outer, err = net.ListenUDP(network, addr)
			if err != nil {
				return err
			}
			defer func() { _ = outer.Close() }()
		}
	}
	ready()
	seen := newReplays()
	if listener != nil {
		return serveTCP(ctx, listener, func(ch *channel) (*session, error) {
			ch.seen = seen
			codec, err := ch.establish(ctx, id, false)
			return &session{ch: ch, id: id, codec: codec, entry: entry, target: target}, err
		})
	}
	var next *greeting
	delay := 250 * time.Millisecond
	for ctx.Err() == nil {
		var conn net.Conn
		switch {
		case client:
			d := net.Dialer{Timeout: 5 * time.Second}
			conn, err = d.DialContext(ctx, network, p.Addr)
		default:
			conn = outer
		}
		if err == nil {
			udp, _ := conn.(*net.UDPConn)
			if udp != nil {
				socketbuf.TuneReceive(udp, true)
			}
			ch := &channel{Conn: conn, udp: udp, seen: seen, next: next}
			next = nil
			stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
			codec, e := ch.establish(ctx, id, client)
			if e == nil {
				delay = 250 * time.Millisecond
				s := session{ch: ch, id: id, codec: codec, entry: entry, target: target}
				s.run(ctx)
				next = ch.next
			}
			stop()
			if outer == nil {
				_ = conn.Close()
			}
		}
		if client {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(delay):
			}
			delay = min(5*time.Second, 2*delay)
		}
	}
	return nil
}

// serveTCP gives the profile to the newest connection that authenticates.
// The one before may be dead without the kernel knowing yet, so handshakes
// do not wait for it.
func serveTCP(ctx context.Context, l net.Listener, establish func(*channel) (*session, error)) error {
	var wg sync.WaitGroup
	defer wg.Wait()
	outer := ctx // cancelled before anything that depends on it
	ctx, stopAll := context.WithCancel(ctx)
	defer stopAll()
	var (
		mu     sync.Mutex // held while a session runs
		lock   sync.Mutex // guards cancel and turn
		cancel = func() {}
		turn   int
	)
	pending := make(chan struct{}, 16)
	for {
		conn, err := l.Accept()
		if err != nil {
			if outer.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case pending <- struct{}{}:
		default: // too many strangers at once
			_ = conn.Close()
			continue
		}
		wg.Go(func() {
			defer func() { _ = conn.Close() }()
			stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
			defer stop()
			s, err := establish(&channel{Conn: conn})
			<-pending
			if err != nil {
				return
			}
			lock.Lock()
			cancel()
			own, end := context.WithCancel(ctx)
			defer end()
			cancel = end
			turn++
			mine := turn
			lock.Unlock()
			mu.Lock()
			defer mu.Unlock()
			lock.Lock()
			newest := mine == turn
			lock.Unlock()
			if newest {
				s.run(own)
			}
		})
	}
}
