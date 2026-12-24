package node

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math/rand/v2"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/session"
)

// A speed test runs over ordinary streams of the session with a peer, so it
// measures what users get: the same lanes, quotas and limits. The far node
// recognises the reserved destination below; one that does not know it
// refuses the stream as an exit it cannot reach.
const (
	speedTestHost = "speedtest.marmot.invalid" // RFC 2606: never a real name
	speedTestPort = 1

	maxSpeedTime    = 15 * time.Second
	maxSpeedStreams = 16
	// Streams a node serves at once, so that peers cannot pile tests up.
	maxSpeedServed = 2*maxSpeedStreams + 2

	speedDown = 'd' // peer sends for the given time
	speedUp   = 'u' // peer reads to the end, then answers with the byte count
	speedPing = 'p' // peer returns every 8 bytes
)

// ErrSpeedTestUnsupported means the peer refused, as an older version does.
var ErrSpeedTestUnsupported = errors.New("the peer refused the speed test; it may need a newer Marmot")

// SpeedResult is the outcome of one speed test.
type SpeedResult struct {
	DownBps     int64   `json:"downBps"` // from the peer, bits per second
	UpBps       int64   `json:"upBps"`
	IdlePingMs  float64 `json:"idlePingMs"`
	LoadPingMs  float64 `json:"loadPingMs"` // while downloading and uploading
	Streams     int     `json:"streams"`
	DurationSec float64 `json:"durationSec"` // of each direction
}

func isSpeedTest(h frame.StreamHeader) bool {
	return h.Proto == core.ProtoTCP && h.Dest.Host == speedTestHost && h.Dest.Port == speedTestPort
}

// serveSpeedTest is the far side. It owns st.
func (n *Node) serveSpeedTest(ctx context.Context, st session.Stream) {
	defer func() { _ = st.Close() }()
	defer n.speedTests.Add(-1)
	if n.speedTests.Add(1) > maxSpeedServed {
		_, _ = st.Write([]byte{frame.ReplyDenied})
		return
	}
	stop := context.AfterFunc(ctx, func() { _ = st.Close() })
	defer stop()
	_ = st.SetReadDeadline(time.Now().Add(3 * maxSpeedTime))
	_ = st.SetWriteDeadline(time.Now().Add(3 * maxSpeedTime))
	if _, err := st.Write([]byte{frame.ReplyOK}); err != nil {
		return
	}
	var req [5]byte
	if _, err := io.ReadFull(st, req[:]); err != nil {
		return
	}
	length := min(time.Duration(binary.BigEndian.Uint32(req[1:]))*time.Millisecond, maxSpeedTime)
	switch req[0] {
	case speedDown:
		sendFor(st, length)
	case speedUp:
		n, _ := io.Copy(io.Discard, st)
		_, _ = st.Write(binary.BigEndian.AppendUint64(nil, uint64(n))) //nolint:gosec // a byte count
	case speedPing:
		var b [8]byte
		for {
			if _, err := io.ReadFull(st, b[:]); err != nil {
				return
			}
			if _, err := st.Write(b[:]); err != nil {
				return
			}
		}
	}
}

// sendFor writes incompressible data for d.
func sendFor(w io.Writer, d time.Duration) {
	block := make([]byte, 64<<10)
	for i := 0; i+8 <= len(block); i += 8 {
		binary.LittleEndian.PutUint64(block[i:], rand.Uint64()) //nolint:gosec // filler
	}
	for end := time.Now().Add(d); time.Now().Before(end); {
		if _, err := w.Write(block); err != nil {
			return
		}
	}
}

// SpeedTest measures the link to peer: each direction for d over the given
// number of streams, and the round trip before and during that.
func (n *Node) SpeedTest(ctx context.Context, peer core.NodeID, d time.Duration, streams int) (SpeedResult, error) {
	d = min(max(d, time.Second), maxSpeedTime)
	streams = min(max(streams, 1), maxSpeedStreams)
	ctx, cancel := context.WithTimeout(ctx, 3*d+20*time.Second)
	defer cancel()
	res := SpeedResult{Streams: streams, DurationSec: d.Seconds()}
	tunnel := n.speedTunnel(peer)

	ping, err := n.openSpeed(ctx, tunnel, peer, speedPing, 0)
	if err != nil {
		return res, err
	}
	defer func() { _ = ping.Close() }()
	idle, err := pings(ctx, ping, 10, 50*time.Millisecond)
	if err != nil {
		return res, err
	}
	res.IdlePingMs = median(idle)

	loaded := make(chan []float64, 1)
	loadCtx, loadDone := context.WithCancel(ctx)
	go func() {
		list, _ := pings(loadCtx, ping, int(2*maxSpeedTime/(100*time.Millisecond)), 100*time.Millisecond)
		loaded <- list
	}()
	down, err := n.speedDirection(ctx, tunnel, peer, speedDown, d, streams)
	var up int64
	if err == nil {
		up, err = n.speedDirection(ctx, tunnel, peer, speedUp, d, streams)
	}
	loadDone()
	res.LoadPingMs = median(<-loaded)
	res.DownBps, res.UpBps = down, up
	return res, err
}

// speedTunnel returns a tunnel that has a session with peer when the node has
// no session with it outside tunnels.
func (n *Node) speedTunnel(peer core.NodeID) core.NodeID {
	allowed := []core.NodeID{peer}
	if s, _ := n.routeSessionsScoped("", allowed, core.ProtoTCP, core.ClassTunneled, speedTestHost); len(s) > 0 {
		return ""
	}
	n.mu.RLock()
	ids := make([]core.NodeID, 0, len(n.tunnels))
	for id := range n.tunnels {
		ids = append(ids, id)
	}
	n.mu.RUnlock()
	slices.Sort(ids)
	for _, id := range ids {
		if s, _ := n.routeSessionsScoped(id, allowed, core.ProtoTCP, core.ClassTunneled, speedTestHost); len(s) > 0 {
			return id
		}
	}
	return ""
}

func (n *Node) openSpeed(ctx context.Context, tunnel, peer core.NodeID, kind byte, d time.Duration) (session.Stream, error) {
	st, err := n.openStream(ctx, []core.NodeID{peer}, frame.StreamHeader{
		Proto: core.ProtoTCP, Class: core.ClassTunneled, TargetPort: speedTestPort,
		Client: netip.AddrPortFrom(netip.IPv4Unspecified(), 0),
		Dest:   frame.Destination{Host: speedTestHost, Port: speedTestPort},
	}, openOptions{tunnelID: tunnel})
	if err != nil {
		var re *session.ReplyError
		if errors.As(err, &re) {
			return nil, ErrSpeedTestUnsupported
		}
		return nil, err
	}
	req := binary.BigEndian.AppendUint32([]byte{kind}, uint32(d.Milliseconds())) //nolint:gosec // at most maxSpeedTime
	if _, err := st.Write(req); err != nil {
		_ = st.Close()
		return nil, err
	}
	return st, nil
}

// speedDirection returns the bits per second carried in one direction.
func (n *Node) speedDirection(ctx context.Context, tunnel, peer core.NodeID, kind byte, d time.Duration, streams int) (int64, error) {
	list := make([]session.Stream, 0, streams)
	defer func() {
		for _, st := range list {
			_ = st.Close()
		}
	}()
	for range streams {
		st, err := n.openSpeed(ctx, tunnel, peer, kind, d)
		if err != nil {
			return 0, err
		}
		list = append(list, st)
	}
	stop := context.AfterFunc(ctx, func() {
		for _, st := range list {
			_ = st.Close()
		}
	})
	defer stop()
	var total, failed atomic.Int64
	var wg sync.WaitGroup
	start := time.Now()
	for _, st := range list {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if kind == speedDown {
				got, _ := io.Copy(io.Discard, st)
				total.Add(got)
				return
			}
			sendFor(st, d)
			cw, ok := st.(interface{ CloseWrite() error })
			var got [8]byte
			if !ok || cw.CloseWrite() != nil {
				failed.Add(1)
				return
			}
			if _, err := io.ReadFull(st, got[:]); err != nil {
				failed.Add(1)
				return
			}
			total.Add(int64(binary.BigEndian.Uint64(got[:]))) //nolint:gosec // a byte count
		}()
	}
	wg.Wait()
	took := time.Since(start)
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if failed.Load() > 0 || total.Load() == 0 {
		return 0, errors.New("speed test: the link failed during the test")
	}
	return int64(float64(total.Load()*8) / took.Seconds()), nil
}

// pings measures up to count round trips; it stops without error when ctx
// ends.
func pings(ctx context.Context, st session.Stream, count int, every time.Duration) ([]float64, error) {
	var out []float64
	var b [8]byte
	for range count {
		if ctx.Err() != nil {
			break
		}
		start := time.Now()
		_ = st.SetReadDeadline(start.Add(10 * time.Second))
		if _, err := st.Write(b[:]); err != nil {
			return out, err
		}
		if _, err := io.ReadFull(st, b[:]); err != nil {
			return out, err
		}
		// A coarse clock can show no time at all; 0 stands for "not measured".
		out = append(out, max(0.01, float64(time.Since(start).Microseconds())/1000))
		select {
		case <-ctx.Done():
		case <-time.After(every):
		}
	}
	return out, nil
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	slices.Sort(v)
	return v[len(v)/2]
}
