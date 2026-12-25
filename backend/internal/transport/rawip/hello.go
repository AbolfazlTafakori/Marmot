package rawip

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"marmot/internal/transport"
)

// A decoy TLS ClientHello at the start of a faketcp flow names an allowed
// domain, so a network that blocks by the server name in the first bytes
// lets the flow through (ADR-0025). It carries no TLS: the record is thrown
// away, and the tunnel's own bytes follow. It is cover, not security.
const (
	tlsHandshake   = 0x16
	tlsRecordLimit = 1 << 14
)

// clientHello builds one TLS 1.2 record carrying a ClientHello whose only
// extension of interest is the server name sni.
func clientHello(sni string) ([]byte, error) {
	if sni == "" || len(sni) > 253 || strings.ContainsAny(sni, " \r\n\t/") {
		return nil, errors.New("faketcp: invalid decoy_sni")
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, err
	}
	sid := make([]byte, 32)
	if _, err := rand.Read(sid); err != nil {
		return nil, err
	}
	u16 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint16(b, uint16(v)) }

	// server_name extension (type 0)
	server := append([]byte{0}, u16(nil, len(sni))...)
	server = append(server, sni...)
	serverList := u16(nil, len(server))
	serverList = append(serverList, server...)
	sniExt := u16([]byte{0, 0}, len(serverList))
	sniExt = append(sniExt, serverList...)

	// supported_versions (43): TLS 1.3 and 1.2
	sv := u16([]byte{0, 43}, 5)
	sv = append(sv, 4, 0x03, 0x04, 0x03, 0x03)
	// supported_groups (10): x25519, secp256r1
	groups := u16([]byte{0, 10}, 6)
	groups = append(groups, 0, 4, 0x00, 0x1d, 0x00, 0x17)
	// signature_algorithms (13)
	sig := u16([]byte{0, 13}, 6)
	sig = append(sig, 0, 4, 0x04, 0x03, 0x08, 0x04)
	exts := append(append(append(sniExt, sv...), groups...), sig...)

	var hs []byte
	hs = append(hs, 0x03, 0x03)                                           // client_version TLS 1.2
	hs = append(hs, random[:]...)                                         // random
	hs = append(hs, 32)                                                   // session id length
	hs = append(hs, sid...)                                               // session id
	hs = append(hs, u16(nil, 8)...)                                       // cipher suites length
	hs = append(hs, 0x13, 0x01, 0x13, 0x02, 0x13, 0x03, 0xc0, 0x2f, 1, 0) // suites, then null compression
	hs = append(hs, u16(nil, len(exts))...)
	hs = append(hs, exts...)

	body := append([]byte{1, byte(len(hs) >> 16), byte(len(hs) >> 8), byte(len(hs))}, hs...) // handshake header
	rec := []byte{tlsHandshake, 0x03, 0x01, byte(len(body) >> 8), byte(len(body))}
	return append(rec, body...), nil
}

// stripHello removes a leading TLS handshake record from the first bytes of a
// flow. It returns the rest and whether the whole record was present. A flow
// that does not begin with one is refused when decoy is on.
func stripHello(b []byte) (rest []byte, done, bad bool) {
	if len(b) < 5 || b[0] != tlsHandshake {
		return b, false, true
	}
	n := int(binary.BigEndian.Uint16(b[3:5]))
	if n == 0 || n > tlsRecordLimit {
		return b, false, true
	}
	if 5+n > len(b) {
		return b, false, false // the record spans segments; wait for more
	}
	return b[5+n:], true, false
}

// desyncOption reads the faketcp desync option. "fake-ttl" injects a low-TTL
// decoy segment at connection start to desync a DPI reassembler; "fake-ttl=N"
// sets the hop count (1-16, default 4). It returns 0 when the option is absent.
func desyncOption(opts map[string]any) (int, error) {
	s, err := transport.StringOption(opts, "desync", "")
	if err != nil || s == "" {
		return 0, err
	}
	mode, arg, _ := strings.Cut(s, "=")
	if mode != "fake-ttl" {
		return 0, fmt.Errorf("faketcp: unknown desync %q (want fake-ttl)", s)
	}
	ttl := 4
	if arg != "" {
		n, e := strconv.Atoi(arg)
		if e != nil || n < 1 || n > 16 {
			return 0, fmt.Errorf("faketcp: desync ttl must be 1-16, got %q", arg)
		}
		ttl = n
	}
	return ttl, nil
}
