package udp

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"marmot/internal/transport"
)

// A look puts the header of a common UDP protocol before each masked
// datagram, for networks that throttle UDP they cannot name (ADR-0025). The
// header is only decoration: receivers skip it, and nothing depends on it.
type look struct {
	name  string
	size  int
	align int // datagram lengths are multiples of this, 0 for any
	first func(b byte) bool
	put   func(b []byte, st *lookState, seq uint64) // b is the whole datagram
}

// lookState is what stays the same in the headers of one connection.
type lookState struct {
	seq   atomic.Uint64
	id    [8]byte
	start time.Time
}

func newLookState() *lookState {
	st := &lookState{start: time.Now()}
	_, _ = rand.Read(st.id[:])
	st.seq.Store(uint64(binary.BigEndian.Uint16(st.id[6:])))
	return st
}

const maxLook = 16

var looks = []look{
	// A video stream: version 2, dynamic payload type, 90 kHz clock.
	{name: "srtp", size: 12, first: func(b byte) bool { return b == 0x80 }, put: func(b []byte, st *lookState, seq uint64) {
		b[0], b[1] = 0x80, 96
		binary.BigEndian.PutUint16(b[2:], uint16(seq))                                                                                //nolint:gosec // wraps as in RTP
		binary.BigEndian.PutUint32(b[4:], binary.BigEndian.Uint32(st.id[4:])+uint32(time.Since(st.start)/(33*time.Millisecond))*3000) //nolint:gosec // as above
		copy(b[8:12], st.id[:4])
	}},
	// DTLS 1.2 application data.
	{name: "dtls", size: 13, first: func(b byte) bool { return b == 23 }, put: func(b []byte, _ *lookState, seq uint64) {
		b[0], b[1], b[2] = 23, 0xfe, 0xfd
		binary.BigEndian.PutUint64(b[3:], 1<<48|seq&(1<<48-1))
		binary.BigEndian.PutUint16(b[11:], uint16(len(b)-13)) //nolint:gosec // at most 1,200
	}},
	// WireGuard transport data.
	{name: "wireguard", size: 16, align: 16, first: func(b byte) bool { return b == 4 }, put: func(b []byte, st *lookState, seq uint64) {
		b[0], b[1], b[2], b[3] = 4, 0, 0, 0
		copy(b[4:8], st.id[:4])
		binary.LittleEndian.PutUint64(b[8:], seq)
	}},
	// TURN channel data, as calls through a relay use.
	{name: "turn", size: 4, first: func(b byte) bool { return b == 0x40 }, put: func(b []byte, st *lookState, _ uint64) {
		b[0], b[1] = 0x40, st.id[0]
		binary.BigEndian.PutUint16(b[2:], uint16(len(b)-4)) //nolint:gosec // at most 1,200
	}},
	// A QUIC packet with a short header and an 8-byte connection ID.
	{name: "quic", size: 9, first: func(b byte) bool { return b&0xC0 == 0x40 }, put: func(b []byte, st *lookState, _ uint64) {
		b[0] = 0x40 | b[len(b)-1]&0x3F // the protected bits look random
		copy(b[1:9], st.id[:])
	}},
	// OpenVPN P_DATA_V2.
	{name: "openvpn", size: 8, first: func(b byte) bool { return b == 9<<3 }, put: func(b []byte, st *lookState, seq uint64) {
		b[0] = 9 << 3
		copy(b[1:4], []byte{0, 0, st.id[0]})
		binary.BigEndian.PutUint32(b[4:], uint32(seq)) //nolint:gosec // wraps
	}},
	// GTP-U, the user traffic of mobile networks.
	{name: "gtpu", size: 8, first: func(b byte) bool { return b == 0x30 }, put: func(b []byte, st *lookState, _ uint64) {
		b[0], b[1] = 0x30, 0xff
		binary.BigEndian.PutUint16(b[2:], uint16(len(b)-8)) //nolint:gosec // at most 1,200
		copy(b[4:8], st.id[:4])
	}},
}

// Looks lists the values of the look option.
func Looks() []string {
	var out []string
	for i := range looks {
		out = append(out, looks[i].name)
	}
	return out
}

func lookFromOptions(opts map[string]any) (*look, error) {
	name, err := transport.StringOption(opts, "look", "")
	if err != nil || name == "" {
		return nil, err
	}
	i := slices.IndexFunc(looks, func(l look) bool { return l.name == name })
	if i < 0 {
		return nil, fmt.Errorf("udp: unknown look %q", name)
	}
	return &looks[i], nil
}
