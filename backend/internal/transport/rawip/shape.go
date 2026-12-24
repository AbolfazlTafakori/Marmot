package rawip

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash/crc32"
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
		binary.BigEndian.PutUint16(b[6:], uint16(h.seq)) //nolint:gosec // echo numbers wrap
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
		binary.BigEndian.PutUint16(b[2:], uint16(len(b))) //nolint:gosec // packets are below 64 KiB
		binary.BigEndian.PutUint16(b[4:], uint16(h.seq))  //nolint:gosec // an IP ID wraps
		b[8], b[9] = 64, 17
		copy(b[12:], []byte{10, 0, 0, 3 - side(h.toServer), 10, 0, 0, side(h.toServer)})
		binary.BigEndian.PutUint16(b[10:], checksum(b[:20], 0))
		binary.BigEndian.PutUint16(b[24:], uint16(len(b)-20)) //nolint:gosec // as above
	}},
	"raw-6in4": {proto: "41", head: 48, tagAt: 42, idAt: 40, put: func(b []byte, h header) {
		b[0] = 0x60
		binary.BigEndian.PutUint16(b[4:], uint16(len(b)-40)) //nolint:gosec // packets are below 64 KiB
		b[6], b[7] = 17, 64
		b[8], b[24] = 0xfd, 0xfd
		b[23], b[39] = 3-side(h.toServer), side(h.toServer)
		binary.BigEndian.PutUint16(b[44:], uint16(len(b)-40)) //nolint:gosec // as above
		sum := checksum(b[8:], uint32(17+len(b)-40))          //nolint:gosec // as above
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
		binary.BigEndian.PutUint16(b[22:], uint16(h.seq)) //nolint:gosec // stream numbers wrap
		binary.LittleEndian.PutUint32(b[8:], crc32.Checksum(b, castagnoli))
	}, trim: func(p []byte) []byte {
		n := 12 + int(binary.BigEndian.Uint16(p[14:]))
		if p[12] != 0 || n < 28 || n > len(p) {
			return nil
		}
		return p[:n]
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
		binary.BigEndian.PutUint16(b[start+14:], uint16(n)) //nolint:gosec // packets are below 64 KiB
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
