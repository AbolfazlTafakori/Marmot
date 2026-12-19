package tun

import (
	"bytes"
	"testing"
	"time"
)

type fragmentRecorder struct {
	PacketLink
	frames [][]byte
}

func (r *fragmentRecorder) SendDatagram(frame []byte) error {
	r.frames = append(r.frames, bytes.Clone(frame))
	return nil
}
func TestDirectIPv6Fragments(t *testing.T) {
	now := time.Now()
	for _, size := range []int{40, 1150, 1151, 1280, 1400, 1500} {
		rec := &fragmentRecorder{}
		link := segmentedLink{PacketLink: rec, mtu: 1500}
		pkt := bytes.Repeat([]byte{0x60}, size)
		if err := link.SendDatagram(pkt); err != nil {
			t.Fatal(err)
		}
		if size <= 1150 {
			if len(rec.frames) != 1 || !bytes.Equal(pkt, link.accept(rec.frames[0], now)) {
				t.Fatal(size)
			}
			continue
		}
		if len(rec.frames) != 2 {
			t.Fatal("count")
		}
		x, y := rec.frames[0], rec.frames[1]
		if len(x) > 1150 || len(y) > 1150 || link.accept(y, now) != nil || link.accept(y, now) != nil || !bytes.Equal(pkt, link.accept(x, now)) || link.accept(x, now) != nil || link.accept(y, now) != nil {
			t.Fatal(size)
		}
		if err := link.SendDatagram(pkt); err != nil {
			t.Fatal(err)
		}
		if link.accept(rec.frames[2], now) != nil || link.accept(rec.frames[3], now.Add(fragmentLifetime)) != nil {
			t.Fatal("expired")
		}
		if err := link.SendDatagram(pkt); err != nil {
			t.Fatal(err)
		}
		if link.accept(rec.frames[4], now) != nil || !bytes.Equal(pkt, link.accept(rec.frames[5], now)) {
			t.Fatal("blocked")
		}
	}
}

func TestDirectFragmentLimits(t *testing.T) {
	now := time.Now()
	rec := &fragmentRecorder{}
	link := segmentedLink{PacketLink: rec, mtu: 1280}
	for i := 0; i < 130; i++ {
		if err := link.SendDatagram(bytes.Repeat([]byte{0x60}, 1280)); err != nil {
			t.Fatal(err)
		}
		if link.accept(rec.frames[2*i], now) != nil {
			t.Fatal("partial")
		}
	}
	if link.accept(rec.frames[1], now) != nil || len(link.accept(rec.frames[257], now)) != 1280 {
		t.Fatal("eviction")
	}
	for _, bad := range [][]byte{nil, {0xf0}, make([]byte, 1151), rec.frames[0][:11], append(bytes.Clone(rec.frames[3]), 0)} {
		if link.accept(bad, now) != nil {
			t.Fatal("malformed")
		}
	}
}
