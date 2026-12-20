package generation

import (
	"math"
	"net"
	"path/filepath"
	"testing"

	"marmot/internal/forwarder"
	"marmot/internal/node"
	"marmot/internal/steering"
)

func TestSnapshotEncodingFailure(t *testing.T) {
	server, client := net.Pipe()
	defer func() { _ = server.Close(); _ = client.Close() }()
	invalid := node.Status{Peers: []node.PeerStatus{{Sessions: []node.SessionStatus{{Paths: []node.PathStatus{{Score: math.NaN()}}}}}}}
	if writeSnapshot(server, invalid) == nil {
		t.Fatal("invalid snapshot reported as written")
	}
}

func TestLedgerHandoff(t *testing.T) {
	t.Chdir(t.TempDir())
	l := ledger{ports: func() []steering.PortStatus { return []steering.PortStatus{{ActiveTCP: 3, BytesIn: 42}} }}
	makeWorker := func(sent uint64) (string, func()) {
		dir := t.TempDir()
		stop, err := publish(filepath.Join(dir, ".meter"), func() node.Status {
			return node.Status{Peers: []node.PeerStatus{{ID: "peer", BytesSent: sent, Sessions: []node.SessionStatus{{Streams: 2}}}}, Forwarder: forwarder.Stats{Streams: 9, Active: 2}}
		})
		if err != nil {
			t.Fatal(err)
		}
		l.add(dir)
		return dir, stop
	}
	old, stop := makeWorker(70)
	_, finish := makeWorker(30)
	defer finish()
	check := func(live int) {
		st := l.snapshot()
		if len(st.Peers) != 1 || st.Peers[0].BytesSent != 100 || len(st.Peers[0].Sessions) != live || st.Forwarder.Streams != 18 || st.Forwarder.Active != int64(2*live) || st.Ports[0].BytesIn != 42 {
			t.Fatal(st)
		}
	}
	check(2)
	stop()
	check(2)
	l.fold(old)
	l.fold(old)
	check(1)
}
