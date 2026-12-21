package session

import (
	"bytes"
	"testing"
)

func BenchmarkStreamAccounting(b *testing.B) {
	var s MPSession
	st := newMPStream(&s, 1, true)
	data := make([]byte, 1024)
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		st.sbuf.Write(data)
		s.streamAckedLocked(nil, st, st.ackBase, len(data), false)
		st.rbuf.write(st.readOff, st.readOff, data)
		st.readOff += uint64(st.rbuf.read(st.readOff, data))
	}
}

func TestReceiveGrowthAcrossHole(t *testing.T) {
	r := recvBuf{max: streamWindow}
	original := bytes.Repeat([]byte{7}, 1700)
	r.write(0, 0, original)
	scratch := make([]byte, 1500)
	if r.read(0, scratch) != len(scratch) {
		t.Fatal("short read")
	}
	tail := bytes.Repeat([]byte{3}, 1000)
	r.write(1500, 1700, tail)
	far := bytes.Repeat([]byte{4}, 9000)
	r.write(1500, 3000, far)
	got := make([]byte, 10500)
	if n := r.read(1500, got); n != 1200 || !bytes.Equal(got[:n], append(original[1500:], tail...)) {
		t.Fatal("lost wrapped prefix or crossed hole")
	}
	r.write(2700, 2700, make([]byte, 300))
	if n := r.read(2700, got); n != 9300 || !bytes.Equal(got[300:n], far) {
		t.Fatal("lost buffered tail")
	}
}

func TestOrderedAccountingReusesStorage(t *testing.T) {
	r := rangeSet{}
	if n := testing.AllocsPerRun(1000, func() { r.add(0, 128); r.add(128, 256); r.trimBelow(256) }); n != 0 {
		t.Fatalf("allocations per cycle: %f", n)
	}
	for i := uint64(0); i < 1024; i += 2 {
		r.add(i, i+1)
	}
	r.trimBelow(1024)
	if cap(r.s) > 16 {
		t.Fatal("retained fragmented history")
	}
}
