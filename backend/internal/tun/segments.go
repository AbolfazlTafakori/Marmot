package tun

import (
	"context"
	"encoding/binary"
	"time"
)

// IPv6's minimum MTU exceeds the direct MASQUE datagram budget. Ordinary
// packets stay intact. Larger packets use two tagged, authenticated datagrams.
// A bounded ring tolerates reordering without holding the next packet back.
const (
	fragmentPayload  = 1141
	fragmentLifetime = 2 * time.Second
	fragmentFirst    = 0xf0
	fragmentLast     = 0xf1
)

type fragmentSlot struct {
	id          uint64
	until       time.Time
	first, last []byte
	complete    bool
}
type segmentedLink struct {
	PacketLink
	mtu   int
	next  uint64
	slots [128]fragmentSlot
}

func (l *segmentedLink) SendDatagram(pkt []byte) error {
	if len(pkt) <= 1150 {
		return l.PacketLink.SendDatagram(pkt)
	}
	l.next++
	for i, part := range [][]byte{pkt[:fragmentPayload], pkt[fragmentPayload:]} {
		frame := make([]byte, 9+len(part))
		if i == 0 {
			frame[0] = fragmentFirst
		} else {
			frame[0] = fragmentLast
		}
		binary.BigEndian.PutUint64(frame[1:9], l.next)
		copy(frame[9:], part)
		if err := l.PacketLink.SendDatagram(frame); err != nil {
			return err
		}
	}
	return nil
}

func (l *segmentedLink) accept(frame []byte, now time.Time) []byte {
	if len(frame) == 0 || len(frame) > 1150 {
		return nil
	}
	if frame[0]>>4 == 6 {
		return frame
	}
	if len(frame) <= 9 {
		return nil
	}
	part := frame[9:]
	switch frame[0] {
	case fragmentFirst:
		if len(part) != fragmentPayload || part[0]>>4 != 6 {
			return nil
		}
	case fragmentLast:
		if len(part)+fragmentPayload <= 1150 || len(part)+fragmentPayload > l.mtu {
			return nil
		}
	default:
		return nil
	}
	id := binary.BigEndian.Uint64(frame[1:9])
	slot := &l.slots[id%uint64(len(l.slots))]
	if id == 0 || id < slot.id {
		return nil
	}
	if id != slot.id {
		*slot = fragmentSlot{id: id, until: now.Add(fragmentLifetime)}
	}
	if slot.complete || !now.Before(slot.until) {
		return nil
	}
	if frame[0] == fragmentFirst {
		if slot.first == nil {
			slot.first = append([]byte(nil), part...)
		}
	} else if slot.last == nil {
		slot.last = append([]byte(nil), part...)
	}
	if slot.first == nil || slot.last == nil {
		return nil
	}
	slot.first = append(slot.first, slot.last...)
	pkt := slot.first
	slot.first, slot.last, slot.complete = nil, nil, true
	return pkt
}

func (l *segmentedLink) ReceiveDatagram(ctx context.Context) ([]byte, error) {
	for {
		frame, err := l.PacketLink.ReceiveDatagram(ctx)
		if err != nil {
			return nil, err
		}
		if packet := l.accept(frame, time.Now()); packet != nil {
			return packet, nil
		}
	}
}
