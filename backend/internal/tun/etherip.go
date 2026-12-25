package tun

import "encoding/binary"

// Ethernet over IP without a kernel driver. EoIP is the format of MikroTik
// routers: a GRE header of version 1 with the length and the tunnel ID in
// the place of the key. EtherIP is RFC 3378.
const (
	eoipHeader    = 8
	etherIPHeader = 2
	eoipMagic     = 0x20016400
	etherIPMagic  = 0x3000
	ethernetSize  = 14
)

// etherCodec writes and reads the header in front of each Ethernet frame.
type etherCodec struct {
	eoip bool
	id   uint16
}

func (c etherCodec) size() int {
	if c.eoip {
		return eoipHeader
	}
	return etherIPHeader
}

// put fills the header of a frame of n bytes.
func (c etherCodec) put(b []byte, n int) {
	if !c.eoip {
		binary.BigEndian.PutUint16(b, etherIPMagic)
		return
	}
	binary.BigEndian.PutUint32(b, eoipMagic)
	binary.BigEndian.PutUint16(b[4:], uint16(n))
	binary.LittleEndian.PutUint16(b[6:], c.id)
}

// frame returns the Ethernet frame of a packet, or nil. A keepalive has none.
func (c etherCodec) frame(b []byte) []byte {
	if c.eoip {
		if len(b) < eoipHeader || binary.BigEndian.Uint32(b) != eoipMagic || binary.LittleEndian.Uint16(b[6:]) != c.id {
			return nil
		}
		n := int(binary.BigEndian.Uint16(b[4:]))
		if b = b[eoipHeader:]; n > len(b) {
			return nil
		}
		b = b[:n]
	} else {
		if len(b) < etherIPHeader || binary.BigEndian.Uint16(b) != etherIPMagic {
			return nil
		}
		b = b[etherIPHeader:]
	}
	if len(b) < ethernetSize {
		return nil
	}
	return b
}
