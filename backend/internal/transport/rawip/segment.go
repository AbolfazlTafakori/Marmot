package rawip

import (
	"encoding/binary"
	"net/netip"
)

// TCP flags.
const (
	flagFIN = 1 << 0
	flagSYN = 1 << 1
	flagRST = 1 << 2
	flagPSH = 1 << 3
	flagACK = 1 << 4
)

const (
	tcpHeader     = 20
	tcpDataHeader = tcpHeader + 12 // NOP NOP timestamps
	windowScale   = 10
	lengthPrefix  = 2
)

// segment is a parsed TCP segment.
type segment struct {
	src, dst uint16
	seq, ack uint32
	flags    byte
	tsVal    uint32
	payload  []byte
}

func parseSegment(b []byte) (segment, bool) {
	if len(b) < tcpHeader {
		return segment{}, false
	}
	off := int(b[12]>>4) * 4
	if off < tcpHeader || off > len(b) {
		return segment{}, false
	}
	s := segment{src: binary.BigEndian.Uint16(b), dst: binary.BigEndian.Uint16(b[2:]),
		seq: binary.BigEndian.Uint32(b[4:]), ack: binary.BigEndian.Uint32(b[8:]),
		flags: b[13], payload: b[off:]}
	for o := b[tcpHeader:off]; len(o) > 0; {
		switch {
		case o[0] == 0:
			return s, true
		case o[0] == 1:
			o = o[1:]
			continue
		case len(o) < 2 || int(o[1]) < 2 || int(o[1]) > len(o):
			return s, true
		case o[0] == 8 && o[1] == 10:
			s.tsVal = binary.BigEndian.Uint32(o[2:])
		}
		o = o[o[1]:]
	}
	return s, true
}

// appendSegment builds a segment. SYN segments carry the options a Linux
// client sends, the others only timestamps. The checksum is filled in for
// IPv4; for IPv6 the kernel computes it.
func appendSegment(dst []byte, s segment, tsEcho uint32, src, to netip.Addr) []byte {
	start := len(dst)
	hdr := tcpDataHeader
	if s.flags&flagSYN != 0 {
		hdr = tcpHeader + 20
	}
	dst = binary.BigEndian.AppendUint16(dst, s.src)
	dst = binary.BigEndian.AppendUint16(dst, s.dst)
	dst = binary.BigEndian.AppendUint32(dst, s.seq)
	dst = binary.BigEndian.AppendUint32(dst, s.ack)
	win := uint16(0xFFFF)
	if s.flags&flagSYN != 0 {
		win = 64240
	}
	dst = append(dst, byte(hdr/4)<<4, s.flags, byte(win>>8), byte(win), 0, 0, 0, 0)
	if s.flags&flagSYN != 0 {
		dst = append(dst, 2, 4, 0x05, 0xB4, 4, 2) // MSS 1460, SACK permitted
	} else {
		dst = append(dst, 1, 1)
	}
	dst = append(dst, 8, 10)
	dst = binary.BigEndian.AppendUint32(dst, s.tsVal)
	dst = binary.BigEndian.AppendUint32(dst, tsEcho)
	if s.flags&flagSYN != 0 {
		dst = append(dst, 1, 3, 3, windowScale)
	}
	dst = append(dst, s.payload...)
	if src.Is4() {
		b := dst[start:]
		binary.BigEndian.PutUint16(b[16:], checksum(b, pseudoHeader(src, to, 6, len(b))))
	}
	return dst
}

// pseudoSum folds the checksum pseudo-header of either IP family: the two
// addresses, the protocol and the upper-layer length.
func pseudoSum(src, dst netip.Addr, proto byte, length int) uint32 {
	var sum uint32
	add := func(b []byte) {
		for len(b) >= 2 {
			sum += uint32(binary.BigEndian.Uint16(b))
			b = b[2:]
		}
		if len(b) == 1 {
			sum += uint32(b[0]) << 8
		}
	}
	add(src.AsSlice())
	add(dst.AsSlice())
	return sum + uint32(proto) + uint32(length)
}

func pseudoHeader(src, dst netip.Addr, proto byte, n int) uint32 {
	a, b := src.As4(), dst.As4()
	sum := uint32(proto) + uint32(n)
	for _, x := range [][4]byte{a, b} {
		sum += uint32(binary.BigEndian.Uint16(x[:])) + uint32(binary.BigEndian.Uint16(x[2:]))
	}
	return sum
}

// checksum is the Internet checksum of b, added to sum.
func checksum(b []byte, sum uint32) uint16 {
	acc := uint64(sum)
	for len(b) >= 4 {
		acc += uint64(binary.BigEndian.Uint32(b))
		b = b[4:]
	}
	if len(b) >= 2 {
		acc += uint64(binary.BigEndian.Uint16(b))
		b = b[2:]
	}
	if len(b) == 1 {
		acc += uint64(b[0]) << 8
	}
	for acc>>16 != 0 {
		acc = acc>>16 + acc&0xFFFF
	}
	return ^uint16(acc)
}
