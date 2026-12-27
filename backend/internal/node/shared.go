package node

import (
	"bufio"
	"context"
	"io"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/session"
)

const sharedHost = "shared-tunnel.marmot.invalid"

// SharedHandler handles a request from an authenticated peer.
type SharedHandler func(string, string, []byte) []byte

// SetSharedHandler installs the handler for shared tunnel operations.
func (n *Node) SetSharedHandler(h SharedHandler) {
	n.mu.Lock()
	n.sharedHandler = h
	n.mu.Unlock()
}
func sharedRead(st session.Stream) []byte {
	line, e := bufio.NewReader(io.LimitReader(st, 8193)).ReadBytes('\n')
	if e != nil || len(line) > 8192 {
		return nil
	}
	return line
}
func (n *Node) serveShared(s session.PeerSession, st session.Stream) {
	defer func() { _ = st.Close() }()
	n.mu.RLock()
	h := n.sharedHandler
	n.mu.RUnlock()
	id := string(s.Peer())
	p, ok := n.trialPeer(id)
	key, _ := config.ParsePublicKey(p.PublicKey)
	if h == nil || !ok || !key.Equal(s.PeerKey()) {
		return
	}
	_ = st.SetWriteDeadline(time.Now().Add(8 * time.Second))
	_ = st.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, e := st.Write([]byte{frame.ReplyOK}); e != nil {
		return
	}
	answer := h(id, p.PublicKey, sharedRead(st))
	if len(answer) < 8192 {
		_, _ = st.Write(append(answer, '\n'))
	}
}

// SharedExchange sends one bounded request over an existing authenticated session.
func (n *Node) SharedExchange(ctx context.Context, id, expected string, msg []byte) ([]byte, string) {
	peer := core.NodeID(id)
	sessions, _ := n.routeSessionsScoped(n.speedTunnel(peer), []core.NodeID{peer}, core.ProtoTCP, core.ClassTunneled, sharedHost)
	if len(sessions) == 0 {
		return nil, "offline"
	}
	s := sessions[0].sess
	key, e := config.ParsePublicKey(expected)
	if e != nil || s.Peer() != peer || !key.Equal(s.PeerKey()) || len(msg) >= 8192 {
		return nil, "identity"
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	h := trialHeader()
	h.Dest.Host = sharedHost
	st, e := s.OpenStream(ctx, h)
	if e != nil {
		return nil, "unsupported"
	}
	defer func() { _ = st.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = st.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	_ = st.SetWriteDeadline(deadline)
	_ = st.SetReadDeadline(deadline)
	if _, e = st.Write(append(msg, '\n')); e != nil {
		return nil, "unknown"
	}
	out := sharedRead(st)
	if len(out) == 0 {
		return nil, "unknown"
	}
	return out, ""
}
