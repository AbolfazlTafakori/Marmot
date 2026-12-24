//go:build !linux

package transport

// TCPCounter reads what the kernel counted on the socket below a connection.
type TCPCounter struct{}

// NewTCPCounter returns nil: this platform has no such counters.
func NewTCPCounter(any) *TCPCounter { return nil }

// Segments returns how many segments were sent, and how many of them again.
func (*TCPCounter) Segments() (sent, resent uint32, ok bool) { return 0, 0, false }
