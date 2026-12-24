package session

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/xtaci/smux"

	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/transport"
)

var errStreamHeader = errors.New("read stream header")

// AcceptNextStream skips failed headers only after the offending stream
// has been closed or reset. A cancelled OPEN must not terminate the sole
// accept loop on an otherwise live peer session.
func AcceptNextStream(ctx context.Context, s PeerSession) (Stream, frame.StreamHeader, error) {
	for {
		select {
		case <-ctx.Done():
			return nil, frame.StreamHeader{}, ctx.Err()
		case <-s.Done():
			return nil, frame.StreamHeader{}, io.EOF
		default:
		}
		st, h, err := s.AcceptStream(ctx)
		if !errors.Is(err, errStreamHeader) {
			return st, h, err
		}
	}
}

// headerTimeout bounds how long an accepted stream may take to send its
// header.
const headerTimeout = 10 * time.Second

// smuxConfig sizes windows for long fat links (Iran to Europe is ~100 ms):
// the default 64 KiB per-stream window would cap a stream at ~640 KB/s.
// smux keepalive is off; path liveness is the ResumableConn's job, and a
// failover pause must not look like a dead session.
func smuxConfig() *smux.Config {
	c := smux.DefaultConfig()
	c.Version = 2
	c.KeepAliveDisabled = true
	c.MaxFrameSize = 32 << 10
	c.MaxReceiveBuffer = 16 << 20
	c.MaxStreamBuffer = 2 << 20
	return c
}

// MuxSession is the v1 Session: smux over a ResumableConn.
type MuxSession struct {
	id       crypto.SessionID
	peer     core.NodeID
	tunnelID core.NodeID
	peerKey  ed25519.PublicKey
	local    *crypto.Identity // initiator only: needed to join new paths
	localID  core.NodeID      // initiator only
	role     Role
	caps     uint32
	conn     *ResumableConn
	mux      *smux.Session
	started  time.Time

	closeOnce sync.Once
	wg        sync.WaitGroup
}

var _ acceptedSession = (*MuxSession)(nil)

func newMuxSession(conn *ResumableConn, role Role, id crypto.SessionID, peer core.NodeID,
	peerKey ed25519.PublicKey, caps uint32) (*MuxSession, error) {
	var mux *smux.Session
	var err error
	if role == Initiator {
		mux, err = smux.Client(conn, smuxConfig())
	} else {
		mux, err = smux.Server(conn, smuxConfig())
	}
	if err != nil {
		return nil, fmt.Errorf("session mux: %w", err)
	}
	s := &MuxSession{id: id, peer: peer, peerKey: peerKey, role: role, caps: caps,
		conn: conn, mux: mux, started: time.Now()}
	// If either layer dies on its own, take the other one down too.
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		select {
		case <-conn.Done():
		case <-mux.CloseChan():
		}
		_ = mux.Close()
		conn.shutdown(ErrClosed, frame.CloseShutdown, true)
	}()
	return s, nil
}

// ID returns the session identifier.
func (s *MuxSession) ID() crypto.SessionID { return s.id }

// Peer returns the configured id of the peer node.
func (s *MuxSession) Peer() core.NodeID { return s.peer }

// TunnelID returns the tunnel scope of this session (empty for legacy unscoped sessions).
func (s *MuxSession) TunnelID() core.NodeID { return s.tunnelID }

// PeerKey returns the authenticated key of the peer.
func (s *MuxSession) PeerKey() ed25519.PublicKey { return s.peerKey }

// Role tells whether this node dialed the session.
func (s *MuxSession) Role() Role { return s.role }

// Caps returns the negotiated capability bits.
func (s *MuxSession) Caps() uint32 { return s.caps }

// Version returns 1.
func (s *MuxSession) Version() int { return 1 }

// Tune implements PeerSession; v1 has a single active path and no FEC.
func (s *MuxSession) Tune(Tuning) {}

// addInbound implements acceptedSession.
func (s *MuxSession) addInbound(conn transport.Conn, keys crypto.CipherPair, meta PathMeta) error {
	if !streamCapable(conn) {
		_ = conn.Close()
		return errNeedsV2
	}
	_, err := s.conn.AddPath(newStreamRecordConn(conn, keys), meta)
	return err
}

// revoke implements acceptedSession.
func (s *MuxSession) revoke() {
	s.conn.shutdown(errors.New("peer revoked"), frame.CloseRevoked, true)
}

// Started returns when the session was established.
func (s *MuxSession) Started() time.Time { return s.started }

// Done is closed when the session ends.
func (s *MuxSession) Done() <-chan struct{} { return s.conn.Done() }

// Err returns why the session ended, or nil while it is open.
func (s *MuxSession) Err() error { return s.conn.Err() }

// Stats returns path and byte counters.
func (s *MuxSession) Stats() ConnStats { return s.conn.Stats() }

// NumStreams returns the number of open streams.
func (s *MuxSession) NumStreams() int { return s.mux.NumStreams() }

// OpenStream implements Session.
func (s *MuxSession) OpenStream(ctx context.Context, h frame.StreamHeader) (Stream, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	hdr, err := h.MarshalBinary()
	if err != nil {
		return nil, err
	}
	st, err := s.mux.OpenStream()
	if err != nil {
		return nil, fmt.Errorf("open stream: %w", err)
	}
	deadline, _ := ctx.Deadline()
	clearDeadline := temporaryDeadline(ctx, deadline, st.SetWriteDeadline)
	_, err = st.Write(hdr)
	clearDeadline()
	if err != nil {
		_ = st.Close()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("write stream header: %w", ctx.Err())
		}
		return nil, fmt.Errorf("write stream header: %w", err)
	}
	return &openedStream{st: st}, nil
}

// AcceptStream implements Session.
func (s *MuxSession) AcceptStream(ctx context.Context) (Stream, frame.StreamHeader, error) {
	_ = s.mux.SetDeadline(time.Time{})
	stop := context.AfterFunc(ctx, func() { _ = s.mux.SetDeadline(time.Unix(1, 0)) })
	st, err := s.mux.AcceptStream()
	stop()
	if err != nil {
		if ctx.Err() != nil {
			return nil, frame.StreamHeader{}, ctx.Err()
		}
		return nil, frame.StreamHeader{}, fmt.Errorf("accept stream: %w", err)
	}
	_ = st.SetReadDeadline(time.Now().Add(headerTimeout))
	h, err := frame.ReadStreamHeader(st)
	_ = st.SetReadDeadline(time.Time{})
	if err != nil {
		_ = st.Close()
		return nil, h, fmt.Errorf("%w: %w", errStreamHeader, err)
	}
	return st, h, nil
}

// Join adds another path to this session (initiator only). With rotate,
// the new path replaces the active one make-before-break; otherwise it
// becomes a hot standby. conn is consumed.
func (s *MuxSession) Join(ctx context.Context, conn transport.Conn, meta PathMeta, rotate bool) error {
	if s.role != Initiator {
		_ = conn.Close()
		return ErrNotInitiator
	}
	if !streamCapable(conn) {
		_ = conn.Close()
		return errNeedsV2
	}
	flags := crypto.FlagJoin
	if rotate {
		flags |= crypto.FlagRotate
	}
	hello := crypto.Hello{Flags: flags, SessionID: s.id, NodeID: s.localID, Caps: s.caps, TunnelID: s.tunnelID}
	keys, _, err := clientHandshake(ctx, conn, s.local, s.peerKey, hello)
	if err != nil {
		return fmt.Errorf("join %s: %w", meta, err)
	}
	id, err := s.conn.AddPath(newStreamRecordConn(conn, keys), meta)
	if err != nil {
		return err
	}
	if rotate {
		return s.conn.Promote(id, true)
	}
	return nil
}

// Close implements Session.
func (s *MuxSession) Close() error {
	s.closeOnce.Do(func() {
		_ = s.mux.Close()
		_ = s.conn.Close()
		s.wg.Wait()
	})
	return nil
}

// rawStream is a stream of either session version.
type rawStream interface {
	io.ReadWriteCloser
	SetReadDeadline(t time.Time) error
	SetWriteDeadline(t time.Time) error
}

// openedStream reads the receiver's reply byte before the first data.
// It wraps rather than embeds the stream so that smux's WriteTo is not
// promoted: io.Copy would use it and skip the reply byte.
type openedStream struct {
	st       rawStream
	replied  bool
	replyErr error
}

// ReadBuf implements core.BufReader.
func (s *openedStream) ReadBuf(limit int) (*[]byte, error) {
	if err := s.readReply(); err != nil {
		return nil, err
	}
	if r, ok := s.st.(core.BufReader); ok {
		return r.ReadBuf(limit)
	}
	bp := core.GetBuf(limit)
	n, err := s.st.Read(*bp)
	if n == 0 {
		core.PutBuf(bp)
		return nil, err
	}
	*bp = (*bp)[:n]
	return bp, err
}

func (s *openedStream) Write(b []byte) (int, error)        { return s.st.Write(b) }
func (s *openedStream) Close() error                       { return s.st.Close() }
func (s *openedStream) SetReadDeadline(t time.Time) error  { return s.st.SetReadDeadline(t) }
func (s *openedStream) SetWriteDeadline(t time.Time) error { return s.st.SetWriteDeadline(t) }

// CloseWrite delegates half-close to the underlying stream when supported (v2)
// and reports core.ErrHalfCloseUnsupported on streams without half-close (v1).
func (s *openedStream) CloseWrite() error {
	if cw, ok := s.st.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return core.ErrHalfCloseUnsupported
}

// ReplyError reports that the receiving node refused a stream.
type ReplyError struct{ Code byte }

func (e *ReplyError) Error() string {
	switch e.Code {
	case frame.ReplyRefused:
		return "stream refused by target"
	case frame.ReplyUnreachable:
		return "stream target unreachable"
	case frame.ReplyDenied:
		return "stream denied by policy"
	default:
		return fmt.Sprintf("stream rejected (code %d)", e.Code)
	}
}

func (s *openedStream) Read(b []byte) (int, error) {
	if err := s.readReply(); err != nil {
		return 0, err
	}
	return s.st.Read(b)
}

// readReply consumes the receiver's reply byte once; a refusal is kept
// and returned by every later Read.
func (s *openedStream) readReply() error {
	if s.replied {
		return s.replyErr
	}
	var r [1]byte
	if _, err := io.ReadFull(s.st, r[:]); err != nil {
		return err
	}
	s.replied = true
	if r[0] != frame.ReplyOK {
		s.replyErr = &ReplyError{Code: r[0]}
	}
	return s.replyErr
}

// WritePrefix keeps the speculative first write within the OPEN budget.
func WritePrefix(ctx context.Context, s Stream, b []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline, _ := ctx.Deadline()
	clear := temporaryDeadline(ctx, deadline, s.SetWriteDeadline)
	defer clear()
	n, err := s.Write(b)
	if err == nil && n != len(b) {
		return io.ErrShortWrite
	}
	return err
}

// AwaitReply waits for the receiver's answer before any data, for callers
// that must know the outcome first (TCP steering and SOCKS5). It honours both
// ctx deadlines and cancellation, clears the temporary read deadline before
// returning, and must not run concurrently with Read.
func (s *openedStream) AwaitReply(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline, _ := ctx.Deadline()
	clearDeadline := temporaryDeadline(ctx, deadline, s.st.SetReadDeadline)
	err := s.readReply()
	clearDeadline()
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// IsReplyError reports whether err is a refusal by the receiving node.
func IsReplyError(err error) bool {
	var re *ReplyError
	return errors.As(err, &re)
}
