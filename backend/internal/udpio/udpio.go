// Package udpio moves UDP datagrams in batches where the kernel supports
// it (recvmmsg, sendmmsg, UDP GSO and GRO on Linux) and one by one
// elsewhere. Tunnel nodes spend most of their time in per-datagram system
// calls, so the batch is what makes small packets cheap.
package udpio

import (
	"net/netip"
)

// MaxDatagram is the largest UDP payload.
const MaxDatagram = 0xFFFF

// Packet is one datagram. Data is valid until the next read.
type Packet struct {
	Data []byte
	From netip.AddrPort
}
