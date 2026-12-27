package session

import (
	"context"
	"testing"

	"marmot/internal/fec"
	"marmot/internal/frame"
)

// FEC repairs a packet of a path that went silent from symbols that arrived
// on another one. The stream's reader must wake with the path that delivered
// them: the silent path's own reader may never run again.
func TestRecoveredPacketWakesReaderOfSilentPath(t *testing.T) {
	a, b := newV2Datagram(t, 2, 0, 1, 1)
	if _, err := a.OpenStream(t.Context(), testHeader); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.AcceptStream(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := b.(*MPSession)
	s.mu.Lock()
	silent, live := s.order[0], s.order[1]
	var st *mpStream
	for _, st = range s.streams {
	}
	pn, livePN, off := silent.largestRecv+1000, live.largestRecv+1000, st.recvHigh
	s.mu.Unlock()

	var enc fec.Encoder
	enc.SetParams(1, 1)
	frames := append(frame.AppendStreamHeader(nil, st.id, off, false, 1), 'x')
	enc.Add(frame.AppendFECSymbol(nil, silent.id, pn, frames))
	_, k, parity, ok, err := enc.Flush()
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	const group = 1 << 30 // no group of the session itself
	body := frame.FECRepair{PN: livePN, Group: group, K: uint8(k), M: 1, Index: uint8(k)}.Append(nil)
	if err := s.onRecord(live, frame.TypeRepair, append(body, parity[0]...)); err != nil {
		t.Fatal(err)
	}
	s.releaseWakes(live) // the live path's reader is about to wait again

	s.mu.Lock()
	defer s.mu.Unlock()
	if silent.recovered == 0 || st.recvHigh != off+1 {
		t.Fatal("the packet was not rebuilt")
	}
	if st.wakeHeld {
		t.Fatal("the reader still waits for the silent path")
	}
}
