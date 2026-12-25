package rawip

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"net/netip"
	"sort"
)

// A shape puts our packets behind the header of another IP protocol. These
// protocols have no ports, or ports nobody listens on, so two 16-bit fields
// of each header are ours: the tag, made of the configured port and the
// direction, keeps listeners apart and hides our own packets from us; the
// flow, chosen by the client, keeps clients of one address apart. Both sit
// at fixed offsets so that the kernel can filter on them.
type shape struct {
	proto       string // number, or "icmp" which differs by family
	head        int    // bytes before our packet
	tagAt, idAt int
	echo        bool // replies repeat the sequence of the request
	put         func(b []byte, h header)
	trim        func(pkt []byte) []byte // drops padding; nil if there is none
}

// header is what a shape writes. The tag and flow are already in place.
type header struct {
	seq      uint32
	toServer bool
	v6       bool
	// src and dst are the real outer addresses, for shapes whose header
	// carries a checksum over a pseudo-header (DCCP, UDP-Lite).
	src, dst netip.Addr
}

const greProtoIPv4 = 0x0800

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

var shapes = map[string]*shape{
	// Echo messages. The kernel answers requests by itself, with the tag of
	// our own direction, which the client's filter drops.
	ICMP: {proto: "icmp", head: 12, idAt: 4, tagAt: 8, echo: true, put: func(b []byte, h header) {
		request, reply := echoTypes(h.v6)
		b[0] = reply
		if h.toServer {
			b[0] = request
		}
		binary.BigEndian.PutUint16(b[6:], uint16(h.seq))
		copy(b[10:], b[8:10])
		if !h.v6 { // the kernel fills in ICMPv6 checksums
			binary.BigEndian.PutUint16(b[2:], checksum(b, 0))
		}
	}},
	// GRE with a key (RFC 2890) that carries IPv4.
	"raw-gre": {proto: "47", head: 8, tagAt: 4, idAt: 6, put: func(b []byte, _ header) {
		b[0] = 0x20
		binary.BigEndian.PutUint16(b[2:], greProtoIPv4)
	}},
	// ESP: the SPI is ours, the body looks encrypted because it is.
	"raw-esp": {proto: "50", head: 8, tagAt: 0, idAt: 2, put: func(b []byte, h header) {
		binary.BigEndian.PutUint32(b[4:], h.seq)
	}},
	// L2TPv3 over IP (RFC 3931): a data message is its session ID.
	"raw-l2tp": {proto: "115", head: 4, tagAt: 0, idAt: 2, put: func([]byte, header) {}},
	// EtherIP (RFC 3378): an Ethernet frame with local addresses.
	"raw-etherip": {proto: "97", head: 16, tagAt: 4, idAt: 6, put: func(b []byte, h header) {
		b[0] = 0x30
		b[2] = 0x02
		b[8] = 0x02
		b[13] = side(h.toServer)
		binary.BigEndian.PutUint16(b[14:], greProtoIPv4)
	}},
	// IPv4 and IPv6 in IP: an inner UDP packet between private addresses.
	"raw-ipip": {proto: "4", head: 28, tagAt: 22, idAt: 20, put: func(b []byte, h header) {
		b[0] = 0x45
		binary.BigEndian.PutUint16(b[2:], uint16(len(b)))
		binary.BigEndian.PutUint16(b[4:], uint16(h.seq))
		b[8], b[9] = 64, 17
		copy(b[12:], []byte{10, 0, 0, 3 - side(h.toServer), 10, 0, 0, side(h.toServer)})
		binary.BigEndian.PutUint16(b[10:], checksum(b[:20], 0))
		binary.BigEndian.PutUint16(b[24:], uint16(len(b)-20))
	}},
	"raw-6in4": {proto: "41", head: 48, tagAt: 42, idAt: 40, put: func(b []byte, h header) {
		b[0] = 0x60
		binary.BigEndian.PutUint16(b[4:], uint16(len(b)-40))
		b[6], b[7] = 17, 64
		b[8], b[24] = 0xfd, 0xfd
		b[23], b[39] = 3-side(h.toServer), side(h.toServer)
		binary.BigEndian.PutUint16(b[44:], uint16(len(b)-40))
		sum := checksum(b[8:], uint32(17+len(b)-40))
		if sum == 0 {
			sum = 0xFFFF
		}
		binary.BigEndian.PutUint16(b[46:], sum)
	}},
	// SCTP (RFC 9260): one complete DATA chunk in each packet.
	"raw-sctp": {proto: "132", head: 28, tagAt: 2, idAt: 0, put: func(b []byte, h header) {
		// The chunk length is set already: it does not count the padding.
		copy(b[4:], b[:4]) // verification tag
		b[13] = 3          // first and last fragment
		binary.BigEndian.PutUint32(b[16:], h.seq)
		binary.BigEndian.PutUint16(b[22:], uint16(h.seq))
		binary.LittleEndian.PutUint32(b[8:], crc32.Checksum(b, castagnoli))
	}, trim: func(p []byte) []byte {
		n := 12 + int(binary.BigEndian.Uint16(p[14:]))
		if p[12] != 0 || n < 28 || n > len(p) {
			return nil
		}
		return p[:n]
	}}, // MPLS-in-IP (RFC 4023): two label-stack entries. The top 16 bits of
	// each 20-bit label are ours; the kernel of a filter cares only that the
	// bottom-of-stack bit and TTL look right.
	"raw-mpls": {proto: "137", head: 8, tagAt: 0, idAt: 4, put: func(b []byte, _ header) {
		b[2] &^= 1 // first entry: not bottom of stack
		b[3] = 64  // TTL
		b[6] |= 1  // second entry: bottom of stack
		b[7] = 64
	}},
	// DCCP (RFC 4340): one DCCP-Data packet. Source and destination ports
	// are ours. The checksum covers the header only (CsCov 1).
	"raw-dccp": {proto: "33", head: 16, tagAt: 2, idAt: 0, put: func(b []byte, h header) {
		b[4] = 4        // data offset: four 32-bit words
		b[5] = 1        // checksum coverage: the header
		b[8] = 2<<1 | 1 // type DCCP-Data, extended sequence numbers
		binary.BigEndian.PutUint32(b[12:], h.seq)
		b[6], b[7] = 0, 0
		binary.BigEndian.PutUint16(b[6:], checksum(b[:16], pseudoSum(h.src, h.dst, 33, len(b))))
	}},
	// UDP-Lite (RFC 3828): like UDP, but the length field is the checksum
	// coverage. Eight covers the header, so the body costs no checksum.
	"raw-udplite": {proto: "136", head: 8, tagAt: 2, idAt: 0, put: func(b []byte, h header) {
		binary.BigEndian.PutUint16(b[4:], 8)
		b[6], b[7] = 0, 0
		sum := checksum(b[:8], pseudoSum(h.src, h.dst, 136, len(b)))
		if sum == 0 {
			sum = 0xFFFF
		}
		binary.BigEndian.PutUint16(b[6:], sum)
	}},
}

// side is the last byte of an inner destination address: 1 at the server.
func side(toServer bool) byte {
	if toServer {
		return 1
	}
	return 2
}

func echoTypes(v6 bool) (request, reply byte) {
	if v6 {
		return 128, 129
	}
	return 8, 0
}

// Names lists the carriers of this package.
func Names() []string {
	out := []string{FakeTCP}
	for n := range shapes {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Is reports whether name is a carrier of this package.
func Is(name string) bool { return name == FakeTCP || shapes[name] != nil }

// shapeTags are the tags of the two directions of one port. The low bit
// tells them apart, and none is below 256: ESP and L2TP reserve such IDs.
func shapeTags(name string, port uint16) (toServer, toClient uint16) {
	h := sha256.Sum256(fmt.Appendf(nil, "marmot %s %d", name, port))
	t := (binary.BigEndian.Uint16(h[:]) | 0x100) &^ 1
	return t, t | 1
}

// appendShaped builds one packet from its transport header on.
func (s *shape) appendShaped(b []byte, tag, id uint16, h header, body []byte) []byte {
	start := len(b)
	b = append(b, make([]byte, s.head)...)
	b = append(b, body...)
	if s.trim != nil { // SCTP pads chunks to four bytes
		n := len(b) - start - 12
		for (len(b)-start)%4 != 0 {
			b = append(b, 0)
		}
		binary.BigEndian.PutUint16(b[start+14:], uint16(n))
	}
	p := b[start:]
	binary.BigEndian.PutUint16(p[s.tagAt:], tag)
	binary.BigEndian.PutUint16(p[s.idAt:], id)
	s.put(p, h)
	return b
}

// open returns the flow and our packet, which is empty if pkt is not one.
func (s *shape) open(pkt []byte) (id uint16, body []byte) {
	if len(pkt) <= s.head {
		return 0, nil
	}
	if s.trim != nil {
		if pkt = s.trim(pkt); pkt == nil {
			return 0, nil
		}
	}
	return binary.BigEndian.Uint16(pkt[s.idAt:]), pkt[s.head:]
}
