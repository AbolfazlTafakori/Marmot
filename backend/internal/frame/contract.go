package frame

import "errors"

// FramerKind identifies a concrete wire record framing format distinct from
// Transport (tcp/tls/ws/grpc/quic/udp/cover) and Session version (v1/v2).
type FramerKind string

// Supported wire framers in Marmot.
const (
	FramerStreamV1   FramerKind = "stream-v1"
	FramerStreamV2   FramerKind = "stream-v2"
	FramerDatagramV2 FramerKind = "datagram-v2"
)

// FramerSpec documents the wire contract of a FramerKind: size bounds,
// framing overhead, capabilities, and negotiation requirements (Section 5.4).
type FramerSpec struct {
	Kind              FramerKind
	SessionVersion    int
	MaxPayload        int
	HeaderOverhead    int
	SupportsStream    bool
	SupportsDatagram  bool
	SupportsMultipath bool
	SupportsFEC       bool
	SupportsHalfClose bool
}

// ErrBoundsExceeded is returned when an untrusted wire length exceeds a
// framer's maximum allowed payload prior to buffer allocation.
var ErrBoundsExceeded = errors.New("frame: declared length exceeds framer bounds")

// SupportedFramers returns the canonical inventory of supported wire framers.
func SupportedFramers() []FramerSpec {
	return []FramerSpec{
		{
			Kind:              FramerStreamV1,
			SessionVersion:    1,
			MaxPayload:        MaxBody,
			HeaderOverhead:    2 + headerSize + tagSize, // 2-byte length + header + AEAD tag
			SupportsStream:    true,
			SupportsDatagram:  false,
			SupportsMultipath: false,
			SupportsFEC:       false,
			SupportsHalfClose: false,
		},
		{
			Kind:              FramerStreamV2,
			SessionVersion:    2,
			MaxPayload:        MaxBody,
			HeaderOverhead:    2 + headerSize + tagSize,
			SupportsStream:    true,
			SupportsDatagram:  true,
			SupportsMultipath: true,
			SupportsFEC:       false,
			SupportsHalfClose: true,
		},
		{
			Kind:              FramerDatagramV2,
			SessionVersion:    2,
			MaxPayload:        MaxDatagram,
			HeaderOverhead:    8 + headerSize + tagSize, // 8-byte seq + header + AEAD tag
			SupportsStream:    true,
			SupportsDatagram:  true,
			SupportsMultipath: true,
			SupportsFEC:       true,
			SupportsHalfClose: true,
		},
	}
}

// LookupFramer returns the contract for kind, if supported.
func LookupFramer(kind FramerKind) (FramerSpec, bool) {
	for _, s := range SupportedFramers() {
		if s.Kind == kind {
			return s, true
		}
	}
	return FramerSpec{}, false
}

// CheckAllocBounds validates an untrusted length against maxAllowed before
// allocating any slice, preventing memory-exhaustion on malformed wire input.
func CheckAllocBounds(declared, maxAllowed int) error {
	if declared < 0 || declared > maxAllowed {
		return ErrBoundsExceeded
	}
	return nil
}
