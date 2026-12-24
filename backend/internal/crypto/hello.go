package crypto

import (
	"encoding/binary"
	"errors"

	"marmot/internal/core"
)

// ProtocolVersion is the wire protocol version carried in Hello.
const ProtocolVersion = 1

// SessionIDSize is the length of a session identifier.
const SessionIDSize = 16

// SessionID identifies a session across all of its paths.
type SessionID [SessionIDSize]byte

// Hello flags.
const (
	FlagJoin   uint8 = 1 << 0 // join an existing session with a new path
	FlagRotate uint8 = 1 << 1 // make-before-break replacement path
)

// Capability bits.
const (
	CapUDP         uint32 = 1 << 0
	CapRelay       uint32 = 1 << 1
	CapVIPDup      uint32 = 1 << 2
	CapMultipath   uint32 = 1 << 3
	CapDatagrams   uint32 = 1 << 4 // unreliable datagrams for UDP flows (ADR-0019)
	CapTunnelScope uint32 = 1 << 5 // session is scoped to an authenticated TunnelID (Phase 04)

	// capAES: records of this path use AES-256-GCM instead of ChaCha20
	// (ADR-0028). Offered only by processors that compute it themselves. The
	// handshake settles it for each path and hides it from sessions.
	capAES uint32 = 1 << 31
)

// Hello is the initiator's encrypted handshake payload.
type Hello struct {
	Version   uint8
	Flags     uint8
	SessionID SessionID
	Timestamp int64 // unix milliseconds
	Nonce     [16]byte
	NodeID    core.NodeID
	Caps      uint32
	TunnelID  core.NodeID // optional; encoded only when CapTunnelScope is set and non-empty
}

// Welcome status codes.
const (
	StatusOK             uint8 = 0
	StatusUnknownSession uint8 = 1
	StatusRejected       uint8 = 2
	StatusOverloaded     uint8 = 3
)

// Welcome is the responder's encrypted handshake payload.
type Welcome struct {
	Status       uint8
	Caps         uint32
	ResumeOffset uint64
}

var errShortPayload = errors.New("handshake payload too short")

const helloFixed = 1 + 1 + SessionIDSize + 8 + 16 + 1 + 4

// MarshalBinary encodes the Hello payload.
func (h *Hello) MarshalBinary() []byte {
	extra := 0
	if h.Caps&CapTunnelScope != 0 && h.TunnelID != "" {
		extra = 1 + len(h.TunnelID)
	}
	b := make([]byte, 0, helloFixed+len(h.NodeID)+extra)
	b = append(b, h.Version, h.Flags)
	b = append(b, h.SessionID[:]...)
	b = binary.BigEndian.AppendUint64(b, uint64(h.Timestamp))
	b = append(b, h.Nonce[:]...)
	b = append(b, byte(len(h.NodeID)))
	b = append(b, h.NodeID...)
	b = binary.BigEndian.AppendUint32(b, h.Caps)
	if extra > 0 {
		b = append(b, byte(len(h.TunnelID)))
		b = append(b, h.TunnelID...)
	}
	return b
}

// UnmarshalBinary decodes a Hello payload.
func (h *Hello) UnmarshalBinary(b []byte) error {
	if len(b) < helloFixed {
		return errShortPayload
	}
	h.Version, h.Flags = b[0], b[1]
	b = b[2:]
	copy(h.SessionID[:], b)
	b = b[SessionIDSize:]
	h.Timestamp = int64(binary.BigEndian.Uint64(b))
	b = b[8:]
	copy(h.Nonce[:], b)
	b = b[16:]
	n := int(b[0])
	b = b[1:]
	if len(b) < n+4 {
		return errShortPayload
	}
	id, err := core.ParseNodeID(string(b[:n]))
	if err != nil {
		return err
	}
	h.NodeID = id
	h.Caps = binary.BigEndian.Uint32(b[n : n+4])
	rest := b[n+4:]
	h.TunnelID = ""
	if len(rest) == 0 {
		return nil
	}
	if h.Caps&CapTunnelScope == 0 {
		return errShortPayload
	}
	tlen := int(rest[0])
	if tlen == 0 || len(rest) != 1+tlen {
		return errShortPayload
	}
	tid, err := core.ParseNodeID(string(rest[1 : 1+tlen]))
	if err != nil {
		return err
	}
	h.TunnelID = tid
	return nil
}

const welcomeSize = 1 + 4 + 8

// MarshalBinary encodes the Welcome payload.
func (w *Welcome) MarshalBinary() []byte {
	b := make([]byte, 0, welcomeSize)
	b = append(b, w.Status)
	b = binary.BigEndian.AppendUint32(b, w.Caps)
	return binary.BigEndian.AppendUint64(b, w.ResumeOffset)
}

// UnmarshalBinary decodes a Welcome payload.
func (w *Welcome) UnmarshalBinary(b []byte) error {
	if len(b) != welcomeSize {
		return errShortPayload
	}
	w.Status = b[0]
	w.Caps = binary.BigEndian.Uint32(b[1:])
	w.ResumeOffset = binary.BigEndian.Uint64(b[5:])
	return nil
}
