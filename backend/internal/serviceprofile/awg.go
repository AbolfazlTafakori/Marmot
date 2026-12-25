package serviceprofile

import (
	"crypto/sha256"
	"encoding/binary"
)

// AWGParams are the AmneziaWG obfuscation knobs both ends of an awg link share.
// They are derived deterministically from the shared Obfuscation word so the
// in-process engine and an exported client config never disagree.
type AWGParams struct {
	Jc, Jmin, Jmax, S1, S2 int
	H                      [4]uint32
}

// DeriveAWG turns the shared word into the parameter set. The junk packet count
// aside, both ends must agree on all of these for the handshake to complete.
func DeriveAWG(word string) AWGParams {
	h := sha256.Sum256([]byte("marmot-awg " + word))
	s1, s2 := 15+int(h[0])%64, 15+int(h[1])%64
	if s1+56 == s2 { // would make the padded handshake messages equally long
		s2++
	}
	p := AWGParams{Jc: 3 + int(h[2])%6, Jmin: 40, Jmax: 40 + int(h[3])%64 + 30, S1: s1, S2: s2}
	for i := range uint32(4) {
		// One quarter of the range each keeps the four distinct, and clear of
		// WireGuard's own 1 to 4.
		p.H[i] = binary.BigEndian.Uint32(h[4+4*i:])%(1<<30-8) + 8 + i<<30
	}
	return p
}
